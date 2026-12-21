package deploy

import (
	"archive/tar"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeedom/jeehost/internal/docker"
	"github.com/jeedom/jeehost/internal/tasks"
)

func rescueInput(s State, action string) RescueRequest {
	r := RescueRequest{InstanceID: s.ID, ContainerID: s.ContainerID, Action: action, Confirm: action}
	if action == "diagnose" {
		r.Confirm = ""
	}
	return r
}
func tryRescue(m *Manager, r RescueRequest) error {
	_, err := m.Tasks.Run(context.Background(), "jeedom-rescue-"+r.Action, m.RescueWork(r))
	return err
}

type probeEngine struct {
	*fakeEngine
	t                   *testing.T
	busy, helperRemoved bool
	commands            []string
}

var helperID = strings.Repeat("c", 64)

func (f *probeEngine) CreateContainer(ctx context.Context, name string, s docker.Create) (string, error) {
	mounts := s.HostConfig.Mounts
	if s.Image != f.container.Image || !s.HostConfig.AutoRemove || s.HostConfig.Privileged || s.User != "www-data" || s.HostConfig.NetworkMode != "none" || len(mounts) != 1 || mounts[0].Source != HTMLVolume || !mounts[0].ReadOnly || len(s.HostConfig.Binds) > 0 {
		f.t.Fatal("unsafe diagnostic helper", s)
	}
	return helperID, nil
}
func (f *probeEngine) Start(ctx context.Context, id string) error {
	if id == helperID {
		return nil
	}
	return f.fakeEngine.Start(ctx, id)
}
func (f *probeEngine) Stop(ctx context.Context, id string) error {
	if id == helperID {
		f.helperRemoved = true
		return nil
	}
	return f.fakeEngine.Stop(ctx, id)
}
func (f *probeEngine) RemoveContainer(ctx context.Context, id string) error {
	if id != helperID {
		f.t.Fatal("unexpected removal")
	}
	f.helperRemoved = true
	return nil
}
func (f *probeEngine) ExecMaintenance(ctx context.Context, id string, argv []string) ([]byte, error) {
	if argv[0] != "flock" || argv[3] != "timeout" {
		f.t.Fatal("unbounded command")
	}
	scope := argv[len(argv)-1]
	f.commands = append(f.commands, scope)
	if id == helperID && scope == "files" {
		return []byte(`{"vendor":"error","core":"ok","secret":"demo-secret","image":"demo-secret"}`), nil
	}
	if id != f.container.ID || !f.container.State.Running {
		f.t.Fatal("wrong exec target")
	}
	switch scope {
	case "services":
		return []byte(`{"database":"ok","http":"error","cron":"ok","tables":"error"}`), nil
	case "safe", "normal":
		return []byte("OK"), nil
	case "idle":
		if !f.busy {
			return []byte("IDLE"), nil
		}
	}
	return nil, errors.New("demo-secret")
}
func rescueFixture(t *testing.T) (*Manager, *probeEngine, string) {
	m, f, path := localFixture(t)
	e := &probeEngine{fakeEngine: f, t: t}
	m.Engine = func() (Engine, error) { return e, nil }
	return m, e, path
}
func TestRescueDiagnosis(t *testing.T) {
	for _, running := range []bool{false, true} {
		m, f, _ := rescueFixture(t)
		f.container.State.Running = running
		if err := tryRescue(m, rescueInput(stateOf(t, m), "diagnose")); err != nil {
			t.Fatal(err)
		}
		d := m.LastDiagnosis()
		if d == nil || d.Checks["vendor"] != "error" || d.Checks["image"] != "unknown" || d.Checks["secret"] != "" || !f.helperRemoved || f.stops != 0 || f.starts != 1 {
			t.Fatal("diagnosis changed instance or leaked output", d)
		}
		if running != (d.Checks["database"] == "ok") || (!running && d.Checks["http"] != "unknown") {
			t.Fatal(d)
		}
		s := stateOf(t, m)
		s.ContainerID = strings.Repeat("e", 64)
		if SaveState(m.StatePath, s) != nil || m.LastDiagnosis() != nil {
			t.Fatal("stale report")
		}
	}
}
func TestRescueRejectsStaleAndBusy(t *testing.T) {
	m, f, _ := rescueFixture(t)
	s := stateOf(t, m)
	for _, key := range []string{"action", "instance", "container", "confirmation", "archive", "busy", "foreign"} {
		r := rescueInput(s, "cache")
		switch key {
		case "action":
			r.Action = "shell"
			r.Confirm = "shell"
		case "instance":
			r.InstanceID = strings.Repeat("e", 32)
		case "container":
			r.ContainerID = helperID
		case "confirmation":
			r.Confirm = ""
		case "archive":
			r.Backup = "../a.tar.gz"
		case "busy":
			f.busy = true
		case "foreign":
			f.busy = false
			delete(f.volumes, HTMLVolume)
		}
		if err := tryRescue(m, r); err == nil || strings.Contains(err.Error(), "demo-secret") || f.stops != 0 {
			t.Fatal(key, err)
		}
	}
}
func TestRescuePluginAndCache(t *testing.T) {
	m, f, path := rescueFixture(t)
	for _, a := range []string{"safe", "normal"} {
		if err := tryRescue(m, rescueInput(stateOf(t, m), a)); err != nil {
			t.Fatal(err)
		}
	}
	if f.restarts != 2 {
		t.Fatal("no restart")
	}
	action(t, m, "stop", "")
	if err := tryRescue(m, rescueInput(stateOf(t, m), "safe")); err == nil {
		t.Fatal("SQL access on stopped container")
	}
	putLocal(t, path, "cache.tar.gz", "old")
	if err := tryRescue(m, rescueInput(stateOf(t, m), "cache")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(path, "cache.tar.gz")); !errors.Is(err, os.ErrNotExist) || f.container.State.Running || stateOf(t, m).Desired != "stopped" {
		t.Fatal("cache or intent", err)
	}
}
func TestRescueCacheRollbackOnFailedStart(t *testing.T) {
	m, f, path := rescueFixture(t)
	putLocal(t, path, "cache.tar.gz", "old")
	attempts := 0
	m.CheckPort = func() error {
		attempts++
		if attempts == 1 {
			return errors.New("busy")
		}
		return nil
	}
	err := tryRescue(m, rescueInput(stateOf(t, m), "cache"))
	b, _ := os.ReadFile(filepath.Join(path, "cache.tar.gz"))
	if err == nil || string(b) != "old" || !f.container.State.Running || stateOf(t, m).HostChange != nil || attempts != 2 {
		t.Fatal("failed rollback", err)
	}
}
func TestRescueResumeInterruptedSwap(t *testing.T) {
	m, f, path := rescueFixture(t)
	s := stateOf(t, m)
	r := &RepairPlan{ID: strings.Repeat("a", 32), Action: "vendor", Files: map[string]bool{"vendor": true}}
	for _, part := range []string{"old", "new", "old/vendor", "new/vendor"} {
		if err := os.MkdirAll(filepath.Join(path, r.dir(), part), 0700); err != nil {
			t.Fatal(err)
		}
	}
	putLocal(t, path, r.dir()+"/old/vendor/autoload.php", "original")
	s.HostChange = &HostChange{Repair: r, Mode: s.Mode, WasRunning: true}
	s.Mode = "maintenance"
	if err := SaveState(m.StatePath, s); err != nil {
		t.Fatal(err)
	}
	f.container.State.Running = false
	if err := tryRescue(m, rescueInput(s, "cache")); err == nil {
		t.Fatal("interleaved repair")
	}
	if err := tryRescue(m, rescueInput(s, "rollback")); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(path, "vendor/autoload.php"))
	if string(b) != "original" || stateOf(t, m).Mode != "auto" || !f.container.State.Running {
		t.Fatal("old vendor not recovered")
	}
	r.Files["../unsafe"] = true
	if s.Validate() == nil {
		t.Fatal("unchecked journal path")
	}
}
func TestLocalRescueFromStoppedInstance(t *testing.T) {
	for _, scenario := range []string{"success", "changed", "invalid", "resume"} {
		t.Run(scenario, func(t *testing.T) {
			m, e := transitionFixture(t)
			action(t, m, "stop", "")
			s := stateOf(t, m)
			path := filepath.Join(e.root, "backup/user.tar.gz")
			writeTransitionArchive(t, path)
			if scenario == "invalid" {
				putLocal(t, e.root, "backup/user.tar.gz", "incomplete")
			}
			archives, err := m.Backups(context.Background())
			if err != nil || len(archives) != 1 {
				t.Fatal(err)
			}
			r := rescueInput(s, "restore")
			r.Backup, r.Revision, r.Confirm = archives[0].Name, archives[0].Revision, "RESTAURER"
			if scenario == "changed" {
				if err = os.Rename(path, path+".old"); err != nil {
					t.Fatal(err)
				}
				writeTransitionArchive(t, path)
			}
			if scenario == "resume" {
				e.restoreErr = errors.New("interrupted")
			}
			err = tryRescue(m, r)
			if scenario == "changed" || scenario == "invalid" {
				if err == nil || len(e.volumeRemoves) != 0 || stateOf(t, m).ImageChange != nil {
					t.Fatal("unsafe restore", err)
				}
				return
			}
			if scenario == "resume" {
				if err == nil || stateOf(t, m).ImageChange == nil {
					t.Fatal("missing recovery plan")
				}
				e.restoreErr = nil
				err = imageTask(m, false)
			}
			after := stateOf(t, m)
			if err != nil || after.PinnedImage != s.PinnedImage || after.Desired != "stopped" || e.container.State.Running || e.backupCalls != 0 || e.restoreCalls == 0 || len(e.volumeRemoves) != 2 {
				t.Fatal("failed local restore", err, after)
			}
		})
	}
}

func TestRescueFileSwitchAndRepeatedRollback(t *testing.T) {
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	plan := RepairPlan{Action: "core", ID: strings.Repeat("a", 32), Files: map[string]bool{"vendor": true, "core": true, "index.php": false, "composer.json": true, "composer.lock": false}}
	if err := root.MkdirAll(plan.dir()+"/old", 0700); err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{"vendor/autoload.php", "core/php/core.inc.php", "composer.json"} {
		for _, prefix := range []string{"", plan.dir() + "/new/"} {
			if err := root.MkdirAll(prefix+filepath.Dir(file), 0700); err != nil {
				t.Fatal(err)
			}
		}
		putLocal(t, dir, file, "previous")
		putLocal(t, dir, plan.dir()+"/new/"+file, "replacement")
	}
	putLocal(t, dir, plan.dir()+"/new/index.php", "new file")
	putLocal(t, dir, plan.dir()+"/new/composer.lock", "new lock")
	if !plan.valid() {
		t.Fatal("invalid core plan")
	}
	check := func(want string) {
		t.Helper()
		for _, file := range []string{"vendor/autoload.php", "core/php/core.inc.php", "composer.json"} {
			b, err := root.ReadFile(file)
			if err != nil || string(b) != want {
				t.Fatal(file, err, string(b))
			}
		}
	}
	if err := plan.apply(root, false); err != nil {
		t.Fatal(err)
	}
	check("replacement")
	for range 2 {
		if err := plan.apply(root, true); err != nil {
			t.Fatal(err)
		}
		check("previous")
		if _, err := root.Stat("composer.lock"); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("added lock retained", err)
		}
		if _, err := root.Stat("index.php"); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("unexpected file", err)
		}
	}
}

func TestRescueRefusesRedirectedPermissions(t *testing.T) {
	m, f, path := rescueFixture(t)
	for _, name := range []string{"log", "core/config/common.config.php"} {
		dest := filepath.Join(path, name)
		if err := os.MkdirAll(filepath.Dir(dest), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(t.TempDir(), dest); err != nil {
			t.Fatal(err)
		}
		if err := tryRescue(m, rescueInput(stateOf(t, m), "permissions")); err == nil || f.stops != 0 {
			t.Fatal("unsafe permission change", err)
		}
		if err := os.Remove(dest); err != nil {
			t.Fatal(err)
		}
	}
}

func TestLocalArchivePaths(t *testing.T) {
	for _, h := range []tar.Header{
		{Name: "../outside", Typeflag: tar.TypeReg},
		{Name: "/outside", Typeflag: tar.TypeReg},
		{Name: "./bad", Typeflag: tar.TypeLink, Linkname: "../outside"},
		{Name: "./plugins/bad", Typeflag: tar.TypeSymlink, Linkname: "../../outside"},
		{Name: "./plugins/bad", Typeflag: tar.TypeSymlink, Linkname: "/outside"},
		{Name: "fifo", Typeflag: tar.TypeFifo},
	} {
		if localArchiveEntry(&h) {
			t.Fatal("unsafe archive entry", h)
		}
	}
	if !localArchiveEntry(&tar.Header{Name: "./plugins/example/bin/tool", Typeflag: tar.TypeSymlink, Linkname: "../tool"}) {
		t.Fatal("local link rejected")
	}
}

func TestRescueCacheWrittenDuringShutdown(t *testing.T) {
	m, f, path := rescueFixture(t)
	f.stopAfter = func() { putLocal(t, path, "cache.tar.gz", "saved on shutdown") }
	if err := tryRescue(m, rescueInput(stateOf(t, m), "cache")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(path, "cache.tar.gz")); !errors.Is(err, os.ErrNotExist) || !f.container.State.Running || f.stops != 1 {
		t.Fatal("cache retained after restart", err)
	}
}

func TestRescueConfigChangedDuringShutdown(t *testing.T) {
	m, f, path := rescueFixture(t)
	root, err := os.OpenRoot(path)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	putLocal(t, path, configFile, "original credentials")
	info, err := root.Lstat(configFile)
	if err != nil {
		t.Fatal(err)
	}
	r := &RepairPlan{ID: strings.Repeat("b", 32), Action: "core", Files: map[string]bool{"core": true}, inputs: map[string]string{configFile: fileRevision(info)}}
	for _, dir := range []string{"new/core/config", "old"} {
		if err := root.MkdirAll(r.dir()+"/"+dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	putLocal(t, path, r.dir()+"/new/"+configFile, "original credentials")
	s := stateOf(t, m)
	s.HostChange = &HostChange{Repair: r, Mode: s.Mode, WasRunning: true}
	s.Mode = "maintenance"
	if err := SaveState(m.StatePath, s); err != nil {
		t.Fatal(err)
	}
	f.stopAfter = func() { putLocal(t, path, configFile, "new credentials at shutdown") }
	_, err = m.Tasks.Run(context.Background(), "jeedom-rescue-core", func(ctx context.Context, p *tasks.Progress) error {
		return m.finishRepair(ctx, f, s, root, p, false)
	})
	if err == nil || !strings.Contains(err.Error(), "modifiées") {
		t.Fatal("stale copy accepted", err)
	}
	if err = tryRescue(m, rescueInput(s, "rollback")); err != nil {
		t.Fatal(err)
	}
	b, err := root.ReadFile(configFile)
	if err != nil || string(b) != "new credentials at shutdown" || !f.container.State.Running {
		t.Fatal("new configuration lost", err)
	}
}

func TestRescuePreservesPrivatePermissions(t *testing.T) {
	for _, test := range []struct {
		name          string
		before, after os.FileMode
	}{
		{"backup", 0700, 0700}, {"log", 0750, 0750}, {configFile, 0600, 0600}, {configFile, 0777, 0640},
	} {
		m := fileMode{Mode: test.before}.repaired(test.name)
		if m.UID != 33 || m.GID != 33 || m.Mode != test.after || m.repaired(test.name) != m {
			t.Fatal(test, m)
		}
	}
}

func TestRescueRefusesRestartDuringPreparation(t *testing.T) {
	m, f, _ := rescueFixture(t)
	started := *f.container
	f.container.State.StartedAt = m.Now()
	if err := m.checkRescueTarget(context.Background(), f, stateOf(t, m), started); err == nil || f.stops != 0 {
		t.Fatal("restart ignored", err)
	}
}

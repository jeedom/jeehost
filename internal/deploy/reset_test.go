package deploy

import (
	"context"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jeedom/jeego/internal/atomicfile"
	"github.com/jeedom/jeego/internal/docker"
	"github.com/jeedom/jeego/internal/lock"
)

func resetTask(m *Manager, resume bool) error {
	r := ResetRequest{Resume: resume}
	if !resume {
		r.Confirm = "RESET"
	}
	_, err := m.ResetRun(context.Background(), r)
	return err
}

func TestResetOfflineKeepsDigestConfigurationAndModes(t *testing.T) {
	for _, mode := range []string{"auto", "manual", "maintenance"} {
		for _, running := range []bool{true, false} {
			for _, store := range []string{"config", "manifest", "index"} {
				t.Run(mode+"/"+store+"/"+map[bool]string{true: "running", false: "stopped"}[running], func(t *testing.T) {
					m, f := fixture(t)
					f.imageStore = store
					run(t, m)
					s, _ := LoadState(m.StatePath)
					s.Mode = mode
					if mode == "maintenance" {
						s.PreviousMode = "manual"
					}
					if !running {
						s.Desired = "stopped"
						f.container.State.Running = false
					}
					if err := SaveState(m.StatePath, s); err != nil {
						t.Fatal(err)
					}
					settings, _ := os.ReadFile(m.SettingsPath)
					f.resolveErr = errors.New("offline")
					f.pullErr = errors.New("offline")
					if err := resetTask(m, false); err != nil {
						t.Fatal(err)
					}
					after, err := LoadState(m.StatePath)
					currentSettings, _ := os.ReadFile(m.SettingsPath)
					if err != nil || after.Reset != nil || after.ID == s.ID || after.ContainerID == s.ContainerID || after.PinnedImage != s.PinnedImage || after.ImageID != s.ImageID || after.Mode != s.Mode || after.PreviousMode != s.PreviousMode || after.Desired != s.Desired || !reflect.DeepEqual(after.Settings, s.Settings) || string(settings) != string(currentSettings) {
						t.Fatal("reset changed retained configuration", after, err)
					}
					if f.container.State.Running != running || f.creates != 2 || f.pulls != 1 || f.resolveCalls != 1 || f.platformCalls != 0 || len(f.volumeRemoves) != 2 || len(f.volumes) != 2 {
						t.Fatal("reset did not use only the local image or restore running state", f)
					}
					for name, volume := range f.volumes {
						if validateResetVolume(volume, after.ID, name) != nil {
							t.Fatal("new volumes not recognized")
						}
					}
					beforeRemoves := len(f.volumeRemoves)
					if err = resetTask(m, true); err == nil || len(f.volumeRemoves) != beforeRemoves {
						t.Fatal("completed reset replayed", err)
					}
					if _, err = m.ResetRun(context.Background(), ResetRequest{Confirm: "RESET", InstanceID: s.ID}); err == nil || len(f.volumeRemoves) != beforeRemoves {
						t.Fatal("stale web confirmation accepted", err)
					}
				})
			}
		}
	}
}

func TestResetRejectsUnconfirmedForeignSharedAndInvalidResources(t *testing.T) {
	for _, scenario := range []string{"no-confirm", "wrong-confirm", "missing-image", "changed-image", "bad-health", "foreign-container", "foreign-volume", "volume-options", "shared", "bind", "bind-parent", "bind-child", "missing-volume", "paused", "stop-failure", "corrupt-state", "stale-instance"} {
		t.Run(scenario, func(t *testing.T) {
			m, f := fixture(t)
			run(t, m)
			request := ResetRequest{Confirm: "RESET"}
			s, _ := LoadState(m.StatePath)
			switch scenario {
			case "no-confirm":
				request.Confirm = ""
			case "wrong-confirm":
				request.Confirm = "reset"
			case "missing-image":
				f.pulled = false
			case "changed-image":
				s.ImageID = "sha256:" + strings.Repeat("9", 64)
				SaveState(m.StatePath, s)
			case "bad-health":
				f.badHealth = true
			case "foreign-container":
				f.container.Config.Labels = nil
			case "foreign-volume":
				v := f.volumes[SQLVolume]
				v.Labels = nil
				f.volumes[SQLVolume] = v
			case "volume-options":
				v := f.volumes[SQLVolume]
				v.Options = map[string]string{"device": "/foreign"}
				f.volumes[SQLVolume] = v
			case "shared":
				f.others = []docker.Container{{ID: "other", Mounts: []docker.Mount{{Name: SQLVolume}}}}
			case "bind", "bind-parent", "bind-child":
				v := f.volumes[SQLVolume]
				v.Mountpoint = "/var/lib/docker/volumes/sql/_data"
				f.volumes[SQLVolume] = v
				source := v.Mountpoint
				if scenario == "bind-parent" {
					source = "/var/lib/docker"
				}
				if scenario == "bind-child" {
					source += "/mysql"
				}
				f.others = []docker.Container{{ID: "other", Mounts: []docker.Mount{{Type: "bind", Source: source}}}}
			case "missing-volume":
				delete(f.volumes, SQLVolume)
			case "paused":
				f.container.State.Paused = true
			case "stop-failure":
				f.stopErr = errors.New("stop failed")
			case "corrupt-state":
				atomicfile.Write(m.StatePath, []byte("{broken"), 0600)
			case "stale-instance":
				request.InstanceID = "old"
			}
			if _, err := m.ResetRun(context.Background(), request); err == nil {
				t.Fatal("unsafe reset accepted")
			}
			if f.removes != 0 || len(f.volumeRemoves) != 0 || f.creates != 1 {
				t.Fatal("unsafe reset mutated storage")
			}
		})
	}
}

func TestResetResumesEachUnknownMutationWithoutDeletingNewData(t *testing.T) {
	for _, crash := range []string{"container", "html", "sql", "create-html", "create-sql", "create", "start", "health", "stop-new"} {
		t.Run(crash, func(t *testing.T) {
			m, f := fixture(t)
			run(t, m)
			before, _ := LoadState(m.StatePath)
			if crash == "stop-new" {
				before.Desired = "stopped"
				f.container.State.Running = false
				if err := SaveState(m.StatePath, before); err != nil {
					t.Fatal(err)
				}
			}
			powerCut := func() { panic("power cut after Docker accepted mutation") }
			switch crash {
			case "container":
				f.afterRemove = powerCut
			case "html", "sql":
				f.afterVolumeRemove = func(name string) {
					if (crash == "html" && name == HTMLVolume) || (crash == "sql" && name == SQLVolume) {
						powerCut()
					}
				}
			case "create-html", "create-sql":
				f.afterVolumeCreate = func(name string) {
					if (crash == "create-html" && name == HTMLVolume) || (crash == "create-sql" && name == SQLVolume) {
						powerCut()
					}
				}
			case "stop-new":
				f.stopAfter = powerCut
			case "create":
				f.createAfter = powerCut
			case "start":
				f.startAfter = powerCut
			case "health":
				f.unhealthy = true
			}
			ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
			defer cancel()
			if _, err := m.ResetRun(ctx, ResetRequest{Confirm: "RESET"}); err == nil {
				t.Fatal("failure not reported")
			}
			pending, err := LoadState(m.StatePath)
			if err != nil || pending.Reset == nil || !pending.Reset.Confirmed || pending.Mode != "maintenance" {
				t.Fatal("confirmed intention lost", pending, err)
			}
			// Every other deployment mutation must remain blocked, including boot.
			for _, work := range []func() error{
				func() error { _, e := m.Run(context.Background(), nil); return e },
				func() error { _, e := m.Action(context.Background(), "start", ""); return e },
				func() error { return imageTask(m, true) },
				func() error { _, e := m.Tasks.Run(context.Background(), "host", m.HostWork(true)); return e },
			} {
				if err = work(); err == nil {
					t.Fatal("pending reset allowed unrelated mutation")
				}
			}
			if eligible := bootEligible(pending); eligible {
				t.Fatal("boot bypassed reset")
			}
			if due, err := m.recoveryDue(context.Background()); due || err != nil {
				t.Fatal("recovery bypassed reset", err)
			}
			f.afterRemove, f.afterVolumeRemove, f.createAfter, f.startAfter, f.afterVolumeCreate, f.stopAfter = nil, nil, nil, nil, nil, nil
			f.unhealthy = false
			if f.container != nil {
				f.container.State.Health.Status = "healthy"
			}
			// Startup resumes only a valid recorded intention, once.
			if err = m.ResumeReset(context.Background()); err != nil {
				t.Fatal(err)
			}
			m.Tasks.Wait()
			after, err := LoadState(m.StatePath)
			if err != nil || after.Reset != nil || after.ID != pending.Reset.InstanceID || after.ID == before.ID || len(f.volumeRemoves) != 2 || f.creates != 2 || f.container.State.Running != (crash != "stop-new") {
				t.Fatal("reset replayed destruction or failed recovery", after, f, err)
			}
			if err = m.ResumeReset(context.Background()); err != nil {
				t.Fatal(err)
			}
			m.Tasks.Wait()
			if len(f.volumeRemoves) != 2 {
				t.Fatal("startup repeated reset")
			}
		})
	}
}

func TestResetRechecksForeignVolumeOnResumeAndUsesSharedLock(t *testing.T) {
	m, f := fixture(t)
	run(t, m)
	f.volumeRemoveErr = errors.New("deletion refused")
	if err := resetTask(m, false); err == nil {
		t.Fatal("failure hidden")
	}
	f.volumeRemoveErr = nil
	v := f.volumes[SQLVolume]
	v.Labels = nil
	f.volumes[SQLVolume] = v
	if err := resetTask(m, true); err == nil || len(f.volumeRemoves) != 0 {
		t.Fatal("foreign storage deleted on resume", err)
	}
	l, err := lock.Acquire(m.Tasks.LockPath)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if err = resetTask(m, true); !errors.Is(err, lock.ErrBusy) {
		t.Fatal("reset ignored shared lock", err)
	}
}

func TestResetCannotResumeWithoutConfirmedIntention(t *testing.T) {
	m, f := fixture(t)
	run(t, m)
	if err := resetTask(m, true); err == nil {
		t.Fatal("unconfirmed reset resumed")
	}
	s, _ := LoadState(m.StatePath)
	s.Reset = &ResetPlan{Phase: "removing-html", InstanceID: strings.Repeat("c", 32), Mode: "auto"}
	s.Mode = "maintenance"
	if err := SaveState(m.StatePath, s); err == nil {
		t.Fatal("unconfirmed intention persisted")
	}
	if err := atomicfile.WriteJSON(m.StatePath, s); err != nil {
		t.Fatal(err)
	}
	if err := m.ResumeReset(context.Background()); err == nil {
		t.Fatal("unconfirmed intention resumed")
	}
	if len(f.volumeRemoves) != 0 || f.removes != 0 {
		t.Fatal("unconfirmed reset mutated resources")
	}
}

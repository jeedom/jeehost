package deploy

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jeedom/jeehost/internal/atomicfile"
	"github.com/jeedom/jeehost/internal/docker"
	"github.com/jeedom/jeehost/internal/lock"
	"github.com/jeedom/jeehost/internal/tasks"
)

type externalEngine struct {
	Engine
	containers                  map[string]docker.Container
	snapshots                   map[string]docker.Snapshot
	newID                       string
	createErr, externalStartErr error
	created                     json.RawMessage
	removed, started, stopped   []string
	snapshotCalls               int
}

func (e *externalEngine) Containers(context.Context) ([]docker.Container, error) {
	r := []docker.Container{}
	for _, c := range e.containers {
		r = append(r, c)
	}
	return r, nil
}
func (e *externalEngine) Container(_ context.Context, id string) (docker.Container, error) {
	for _, c := range e.containers {
		if c.ID == id || strings.TrimPrefix(c.Name, "/") == id {
			return c, nil
		}
	}
	return docker.Container{}, docker.ErrNotFound
}
func (e *externalEngine) Snapshot(_ context.Context, id string) (docker.Snapshot, error) {
	e.snapshotCalls++
	s, ok := e.snapshots[id]
	if !ok {
		return s, docker.ErrNotFound
	}
	return s, nil
}
func (e *externalEngine) Stats(context.Context, string) (docker.Resources, error) {
	return docker.Resources{}, nil
}
func (e *externalEngine) Rename(_ context.Context, id, name string) error {
	c := e.containers[id]
	c.Name = "/" + name
	e.containers[id] = c
	return nil
}
func (e *externalEngine) Stop(_ context.Context, id string) error {
	e.stopped = append(e.stopped, id)
	c := e.containers[id]
	c.State.Running = false
	c.State.Status = "exited"
	e.containers[id] = c
	return nil
}
func (e *externalEngine) Start(_ context.Context, id string) error {
	if id == e.newID && e.externalStartErr != nil {
		return e.externalStartErr
	}
	e.started = append(e.started, id)
	c := e.containers[id]
	c.State.Running = true
	c.State.Status = "running"
	e.containers[id] = c
	return nil
}
func (e *externalEngine) Restart(ctx context.Context, id string) error { return e.Start(ctx, id) }
func (e *externalEngine) RemoveContainer(_ context.Context, id string) error {
	if e.containers[id].State.Running {
		return errors.New("running")
	}
	e.removed = append(e.removed, id)
	delete(e.containers, id)
	return nil
}
func (e *externalEngine) CreateSnapshot(_ context.Context, name string, spec json.RawMessage) (string, error) {
	if e.createErr != nil {
		return "", e.createErr
	}
	e.created = slices.Clone(spec)
	var c docker.Container
	_ = json.Unmarshal(spec, &c.Config)
	var image struct{ Image string }
	_ = json.Unmarshal(spec, &image)
	c.Image = image.Image
	c.ID = e.newID
	c.Name = "/" + name
	c.State.Status = "created"
	e.containers[c.ID] = c
	return c.ID, nil
}

func existingContainer(id, name string) docker.Container {
	c := docker.Container{ID: strings.Repeat(id, 64), Name: "/" + name, Image: "sha256:" + strings.Repeat("f", 64)}
	c.Config.Image = "redis:7"
	c.Config.Labels = map[string]string{}
	c.State.Status = "running"
	c.State.Running = true
	return c
}
func privateSnapshot(c docker.Container) docker.Snapshot {
	data, _ := json.Marshal(c)
	var s docker.Snapshot
	_ = json.Unmarshal(data, &s)
	s.Config["Env"] = json.RawMessage(`["PASSWORD=private"]`)
	return s
}
func externalManager(t *testing.T, items ...docker.Container) (*Manager, *externalEngine) {
	t.Helper()
	root := t.TempDir()
	tm := tasks.New(filepath.Join(root, "state"), filepath.Join(root, "run"))
	m := New(tm, "")
	m.StatePath = filepath.Join(root, "state", "deployment.json")
	e := &externalEngine{Engine: &fakeEngine{}, containers: map[string]docker.Container{}, snapshots: map[string]docker.Snapshot{}, newID: strings.Repeat("e", 64)}
	for _, c := range items {
		e.containers[c.ID] = c
		e.snapshots[c.ID] = privateSnapshot(c)
	}
	m.Engine = func() (Engine, error) { return e, nil }
	return m, e
}
func markCompose(t *testing.T, c *docker.Container, project, service string) {
	t.Helper()
	dir := t.TempDir()
	file := filepath.Join(dir, "compose.yaml")
	if err := os.WriteFile(file, []byte("services: {}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	c.Config.Labels = map[string]string{composeProjectLabel: project, composeServiceLabel: service, "com.docker.compose.project.working_dir": dir, "com.docker.compose.project.config_files": file}
}

func TestDiscoverExternalContainersGroupsAndPrivateConfiguration(t *testing.T) {
	solo := existingContainer("a", "standalone")
	one := existingContainer("b", "single-web")
	markCompose(t, &one, "single", "web")
	web := existingContainer("c", "stack-web")
	markCompose(t, &web, "stack", "web")
	db := existingContainer("d", "stack-db")
	db.Config.Labels = map[string]string{}
	for k, v := range web.Config.Labels {
		db.Config.Labels[k] = v
	}
	db.Config.Labels[composeServiceLabel] = "db"
	core := existingContainer("1", ContainerName)
	broker := existingContainer("2", "jeehost-service-broker")
	broker.Config.Labels = map[string]string{"io.jeehost.managed": "true"}
	managed := existingContainer("3", "managed-other")
	managed.Config.Labels = map[string]string{"io.jeehost.managed": "true"}
	m, _ := externalManager(t, solo, one, web, db, core, broker, managed)
	m.ComposeRun = func(context.Context, string, ...string) ([]byte, error) { return nil, nil }
	report := m.ObserveExternal(context.Background())
	if report.Error != "" || len(report.Containers) != 4 || len(report.Projects) != 2 {
		t.Fatal(report)
	}
	for _, c := range report.Containers {
		if !slices.Contains(c.Actions, "recreate") {
			t.Fatal(c)
		}
	}
	data, _ := json.Marshal(report)
	if strings.Contains(string(data), "PASSWORD") || strings.Contains(string(data), "compose.yaml") || strings.Contains(string(data), t.TempDir()) {
		t.Fatal("private configuration leaked", string(data))
	}
}

func TestComposeUsesProjectForReplicasAndDelegatesMissingFiles(t *testing.T) {
	first := existingContainer("a", "web-1")
	markCompose(t, &first, "example", "web")
	second := existingContainer("b", "web-2")
	second.Config.Labels = first.Config.Labels
	first.Config.Labels["com.docker.compose.container-number"] = "1"
	second.Config.Labels = map[string]string{}
	for k, v := range first.Config.Labels {
		second.Config.Labels[k] = v
	}
	second.Config.Labels["com.docker.compose.container-number"] = "2"
	m, e := externalManager(t, first, second)
	m.ComposeRun = func(context.Context, string, ...string) ([]byte, error) { return nil, nil }
	report := m.ObserveExternal(context.Background())
	for _, c := range report.Containers {
		if slices.Contains(c.Actions, "recreate") {
			t.Fatal("replicas recreated individually")
		}
	}
	if !slices.Contains(report.Projects[0].Actions, "recreate") {
		t.Fatal(report)
	}
	file := first.Config.Labels["com.docker.compose.project.config_files"]
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	report = m.ObserveExternal(context.Background())
	project := report.Projects[0]
	if !slices.Contains(project.Actions, "update") || project.Reason != "" {
		t.Fatal(report)
	}
	missing := errors.New("compose could not read the source file")
	m.ComposeRun = func(_ context.Context, _ string, args ...string) ([]byte, error) {
		if !slices.Contains(args, file) || !slices.Contains(args, "config") {
			t.Fatal(args)
		}
		return nil, missing
	}
	request := ExternalRequest{Target: project.ID, Revision: project.Revision, Confirm: true}
	_, err := m.Tasks.Run(context.Background(), "docker-update", m.ExternalWork("update", request))
	if !errors.Is(err, missing) || len(e.stopped) != 0 || len(e.removed) != 0 {
		t.Fatalf("expected Compose to report the missing file before replacing containers: %v", err)
	}
}

func TestExternalActionsRejectStaleIdentityAndReservedContainers(t *testing.T) {
	c := existingContainer("a", "test")
	m, e := externalManager(t, c)
	for _, target := range []docker.Container{c, existingContainer("b", ContainerName)} {
		e.containers[target.ID] = target
		r := ExternalRequest{Target: target.ID, Revision: strings.Repeat("0", 64), Confirm: true}
		if _, err := m.Tasks.Run(context.Background(), "docker-remove", m.ExternalWork("remove", r)); err == nil {
			t.Fatal("unsafe operation accepted")
		}
	}
	if len(e.removed) != 0 || len(e.stopped) != 0 {
		t.Fatal(e)
	}
	r := ExternalRequest{Target: c.ID, Revision: externalRevision([]docker.Container{c}), Confirm: true}
	if _, err := m.Tasks.Run(context.Background(), "docker-remove", m.ExternalWork("remove", r)); err != nil {
		t.Fatal(err)
	}
	if len(e.stopped) != 1 || len(e.removed) != 1 || e.removed[0] != c.ID {
		t.Fatal(e)
	}
}

func TestStandaloneRecreationAndRollback(t *testing.T) {
	for _, scenario := range []string{"success", "create failure", "start failure", "stopped"} {
		t.Run(scenario, func(t *testing.T) {
			c := existingContainer("a", "test")
			if scenario == "stopped" {
				c.State.Running = false
				c.State.Status = "exited"
			}
			m, e := externalManager(t, c)
			if scenario == "create failure" {
				e.createErr = errors.New("create failed")
			}
			if scenario == "start failure" {
				e.externalStartErr = errors.New("start failed")
			}
			r := ExternalRequest{Target: c.ID, Revision: externalRevision([]docker.Container{c}), Confirm: true}
			_, err := m.Tasks.Run(context.Background(), "docker-recreate", m.ExternalWork("recreate", r))
			failed := strings.Contains(scenario, "failure")
			if (err != nil) != failed {
				t.Fatal(err)
			}
			if failed {
				old := e.containers[c.ID]
				if old.Name != c.Name || !old.State.Running || len(e.containers) != 1 {
					t.Fatal(e.containers)
				}
			} else {
				next := e.containers[e.newID]
				if next.Name != c.Name || next.State.Running != c.State.Running || len(e.containers) != 1 {
					t.Fatal(e.containers)
				}
			}
			if _, err = os.Stat(m.externalPlanPath()); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("plan retained", err)
			}
		})
	}
}

func TestInterruptedStandaloneRecreationCanResumeWithoutLeakingSecrets(t *testing.T) {
	c := existingContainer("a", "test")
	m, e := externalManager(t, c)
	s := privateSnapshot(c)
	spec, err := s.RecreateSpec()
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	_ = json.Unmarshal(spec, &fields)
	fields["Labels"] = json.RawMessage(`{"io.jeehost.replacement":"` + c.ID + `"}`)
	spec, _ = json.Marshal(fields)
	plan := externalPlan{Original: s, Spec: spec}
	if err = atomicfile.WriteJSON(m.externalPlanPath(), plan); err != nil {
		t.Fatal(err)
	}
	info, _ := os.Stat(m.externalPlanPath())
	if info.Mode().Perm() != 0600 {
		t.Fatal(info.Mode())
	}
	_ = e.Stop(context.Background(), c.ID)
	_ = e.Rename(context.Background(), c.ID, "jeehost-recreate-"+c.ID[:12])
	report := m.ObserveExternal(context.Background())
	if len(report.Containers) != 1 || report.Containers[0].Status != "interrupted" {
		t.Fatal(report)
	}
	data, _ := json.Marshal(report)
	if strings.Contains(string(data), "PASSWORD") {
		t.Fatal(string(data))
	}
	r := ExternalRequest{Target: c.ID, Revision: report.Containers[0].Revision, Confirm: true}
	if _, err = m.Tasks.Run(context.Background(), "docker-recreate", m.ExternalWork("recreate", r)); err != nil {
		t.Fatal(err)
	}
	if !e.containers[e.newID].State.Running {
		t.Fatal(e.containers)
	}
}

func TestComposeRecreationUsesOriginalFilesAndExistingServiceScale(t *testing.T) {
	web := existingContainer("a", "web")
	markCompose(t, &web, "example", "web")
	db := existingContainer("b", "db")
	db.Config.Labels = map[string]string{}
	for k, v := range web.Config.Labels {
		db.Config.Labels[k] = v
	}
	db.Config.Labels[composeServiceLabel] = "db"
	m, e := externalManager(t, web, db)
	var commands [][]string
	m.ComposeRun = func(_ context.Context, dir string, args ...string) ([]byte, error) {
		if dir != web.Config.Labels["com.docker.compose.project.working_dir"] {
			t.Fatal(dir)
		}
		commands = append(commands, slices.Clone(args))
		if slices.Contains(args, "config") {
			return []byte(`{"services":{"web":{},"db":{}}}`), nil
		}
		return nil, nil
	}
	r := ExternalRequest{Target: projectID("example"), Revision: externalRevision([]docker.Container{web, db}), Confirm: true}
	if _, err := m.Tasks.Run(context.Background(), "docker-recreate", m.ExternalWork("recreate", r)); err != nil {
		t.Fatal(err)
	}
	if len(commands) != 2 {
		t.Fatal(commands)
	}
	last := strings.Join(commands[1], " ")
	for _, part := range []string{"--host unix:///var/run/docker.sock", "--project-name example", "--no-deps --force-recreate --no-build --pull never", "--scale db=1 --scale web=1 db web"} {
		if !strings.Contains(last, part) {
			t.Fatal(last, part)
		}
	}
	if len(e.removed) != 0 || e.created != nil {
		t.Fatal("Compose converted to standalone")
	}
}

func TestExternalDiscoveryDoesNotInterfereWithActiveTask(t *testing.T) {
	m, _ := externalManager(t, existingContainer("a", "test"))
	l, err := lock.Acquire(m.Tasks.LockPath)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if !m.ObserveExternal(context.Background()).Busy {
		t.Fatal("task lock ignored")
	}
}

func TestExternalResumeWithoutOriginalKeepsReplacementAndUnblocks(t *testing.T) {
	for _, scenario := range []string{"start failure", "both missing", "no replacement"} {
		t.Run(scenario, func(t *testing.T) {
			c := existingContainer("a", "test")
			m, e := externalManager(t, c)
			s := privateSnapshot(c)
			spec, err := s.RecreateSpec()
			if err != nil {
				t.Fatal(err)
			}
			var fields map[string]json.RawMessage
			_ = json.Unmarshal(spec, &fields)
			fields["Labels"] = json.RawMessage(`{"io.jeehost.replacement":"` + c.ID + `"}`)
			spec, _ = json.Marshal(fields)
			plan := externalPlan{Original: s, Spec: spec}
			if scenario != "no replacement" {
				if _, err = e.CreateSnapshot(context.Background(), "test", spec); err != nil {
					t.Fatal(err)
				}
				plan.NewID = e.newID
			}
			if err = atomicfile.WriteJSON(m.externalPlanPath(), plan); err != nil {
				t.Fatal(err)
			}
			// L’ancien conteneur a disparu hors de Jeehost.
			delete(e.containers, c.ID)
			if scenario == "both missing" {
				delete(e.containers, e.newID)
			}
			e.externalStartErr = errors.New("start failed")
			r := ExternalRequest{Target: c.ID, Revision: plan.revision(), Confirm: true}
			if _, err = m.Tasks.Run(context.Background(), "docker-recreate", m.ExternalWork("recreate", r)); err == nil {
				t.Fatal("failure not reported")
			}
			if scenario == "start failure" {
				if _, ok := e.containers[e.newID]; !ok || len(e.removed) != 0 {
					t.Fatal("replacement deleted", e.containers, e.removed)
				}
			}
			if _, err = os.Stat(m.externalPlanPath()); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("plan still blocks external operations", err)
			}
		})
	}
}

func TestComposeProbeIsCachedAndInvalidated(t *testing.T) {
	calls := 0
	failure := error(nil)
	original := composeVersionCommand
	composeVersionCommand = func(context.Context) error { calls++; return failure }
	t.Cleanup(func() { composeVersionCommand = original; invalidateComposeProbe() })
	invalidateComposeProbe()
	for range 3 {
		if err := composeAvailable(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if calls != 1 {
		t.Fatal("probe repeated", calls)
	}
	invalidateComposeProbe()
	failure = errors.New("plugin absent")
	if err := composeAvailable(context.Background()); err == nil || calls != 2 {
		t.Fatal("invalidation ignored", err, calls)
	}
	invalidateComposeProbe()
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	_ = composeAvailable(cancelled)
	failure = nil
	if err := composeAvailable(context.Background()); err != nil || calls != 4 {
		t.Fatal("cancelled probe cached", err, calls)
	}
}

func TestExternalRecreateVerdictIsCachedPerRevision(t *testing.T) {
	c := existingContainer("a", "test")
	m, e := externalManager(t, c)
	for range 3 {
		r := m.ObserveExternal(context.Background())
		if len(r.Containers) != 1 || !slices.Contains(r.Containers[0].Actions, "recreate") {
			t.Fatal(r)
		}
	}
	if e.snapshotCalls != 1 {
		t.Fatal("snapshot repeated", e.snapshotCalls)
	}
	c.Config.Labels["changed"] = "1"
	e.containers[c.ID] = c
	m.ObserveExternal(context.Background())
	if e.snapshotCalls != 2 {
		t.Fatal("new revision reused old verdict", e.snapshotCalls)
	}
	// Une recréation revérifie toujours la configuration complète.
	r := ExternalRequest{Target: c.ID, Revision: externalRevision([]docker.Container{c}), Confirm: true}
	if _, err := m.Tasks.Run(context.Background(), "docker-recreate", m.ExternalWork("recreate", r)); err != nil || e.snapshotCalls != 3 {
		t.Fatal(err, e.snapshotCalls)
	}
}

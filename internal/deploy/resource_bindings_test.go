package deploy

import (
	"context"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/jeedom/jeehost/internal/atomicfile"
	"github.com/jeedom/jeehost/internal/docker"
)

func TestUpgradeResourcesOnWriteOnly(t *testing.T) {
	m, f := fixture(t)
	run(t, m)
	s, err := LoadState(m.StatePath)
	if err != nil {
		t.Fatal(err)
	}
	s.SchemaVersion, s.Resources = 1, JeedomResources{}
	if err = atomicfile.WriteJSON(m.StatePath, s); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(m.StatePath)
	got, err := LoadState(m.StatePath)
	after, _ := os.ReadFile(m.StatePath)
	if err != nil || got.SchemaVersion != 2 || got.Resources != defaultResources() || got.ContainerID != s.ContainerID || string(before) != string(after) {
		t.Fatal(got, err)
	}
	run(t, m)
	var saved State
	if err = atomicfile.ReadJSON(m.StatePath, &saved); err != nil || saved.SchemaVersion != 2 || f.creates != 1 || f.pulls != 1 {
		t.Fatal(saved, err)
	}
	for _, version := range []int{1, 2, 3} {
		broken := got
		broken.SchemaVersion = version
		broken.Resources.SQL = broken.Resources.HTML
		if SaveState(m.StatePath, broken) == nil {
			t.Fatal("invalid schema or duplicate volume accepted", version)
		}
	}
}

func TestJeedomPhysicalResourcesSurviveRenameAndReplacement(t *testing.T) {
	m, f := fixture(t)
	run(t, m)
	s, err := LoadState(m.StatePath)
	if err != nil {
		t.Fatal(err)
	}
	f.container.Name = "/box-renamed"
	s.Resources.HTML, s.Resources.SQL = "box-data", "box-sql"
	for i, mount := range f.container.Mounts {
		name := map[string]string{HTMLVolume: s.Resources.HTML, SQLVolume: s.Resources.SQL}[mount.Name]
		if name == "" {
			continue
		}
		v := f.volumes[mount.Name]
		delete(f.volumes, mount.Name)
		v.Name = name
		f.volumes[name] = v
		f.container.Mounts[i].Name = name
	}
	if err = SaveState(m.StatePath, s); err != nil {
		t.Fatal(err)
	}
	if _, err = m.Tasks.Run(context.Background(), "recreate", m.RecreateAPIWork(false)); err != nil {
		t.Fatal(err)
	}
	next, err := LoadState(m.StatePath)
	if err != nil || next.ID != s.ID || next.ContainerID == s.ContainerID || next.Resources.Container != "box-renamed" || f.container.Name != "/box-renamed" || len(f.volumes) != 2 || len(f.volumeRemoves) != 0 {
		t.Fatal(next, err)
	}
	f.container.ID = strings.Repeat("a", 64)
	if _, err = m.Action(context.Background(), "stop", ""); err == nil {
		t.Fatal("same name with another ID accepted")
	}
}

func TestServiceMigrationPreservesPendingPlan(t *testing.T) {
	m, e, d := catalogFixture(t)
	e.failCreate = "jeehost-stack-app"
	if err := runCatalog(m, d, "install", ServiceRequest{}); err == nil {
		t.Fatal("expected interruption")
	}
	state, err := m.loadServiceState(d.ID)
	if err != nil || state.Pending == nil {
		t.Fatal(state, err)
	}
	state.SchemaVersion, state.Resources = 1, ServiceResources{}
	if err = atomicfile.WriteJSON(m.serviceStatePath(d.ID), state); err != nil {
		t.Fatal(err)
	}
	id := e.members["jeehost-stack-db"].ID
	e.failCreate = ""
	if err = runCatalog(m, d, "recreate", ServiceRequest{}); err != nil {
		t.Fatal(err)
	}
	s, err := m.loadServiceState(d.ID)
	if err != nil || s.SchemaVersion != 2 || s.Pending != nil || e.members["jeehost-stack-db"].ID != id || s.Resources.Volumes["data"] != "jeehost-stack-data" || s.Resources.Network != "jeehost-stack" {
		t.Fatal(s, err)
	}
	delete(s.Resources.Volumes, "data")
	if err = atomicfile.WriteJSON(m.serviceStatePath(d.ID), s); err != nil {
		t.Fatal(err)
	}
	if err = runCatalog(m, d, "remove", ServiceRequest{}); err == nil || len(e.members) != 2 {
		t.Fatal("incomplete v2 accepted", err)
	}
}

func TestServiceUsesStoredBindingsAndTracksRenamedMember(t *testing.T) {
	m, e, d := catalogFixture(t)
	if err := runCatalog(m, d, "install", ServiceRequest{}); err != nil {
		t.Fatal(err)
	}
	s, err := m.loadServiceState(d.ID)
	if err != nil {
		t.Fatal(err)
	}
	v := e.volumes["jeehost-stack-data"]
	v.Name = "stack-store"
	e.volumes = map[string]docker.Volume{v.Name: v}
	n := e.networks["jeehost-stack"]
	n.Name = "stack-net"
	e.networks = map[string]docker.Network{n.Name: n}
	c := e.members["jeehost-stack-db"]
	delete(e.members, "jeehost-stack-db")
	c.Mounts[0].Name = v.Name
	c.Name = "/renamed-db"
	e.members["renamed-db"] = c
	s.Resources.Volumes["data"] = v.Name
	s.Resources.Network = n.Name
	if err = atomicfile.WriteJSON(m.serviceStatePath(d.ID), s); err != nil {
		t.Fatal(err)
	}
	status := m.ServiceStatus(context.Background(), d)
	if status.Status != "running" || status.Containers[0].Name != "renamed-db" || status.Volumes["data"] != v.Name {
		t.Fatal(status)
	}
	if err = runCatalog(m, d, "recreate", ServiceRequest{}); err != nil {
		t.Fatal(err)
	}
	actual := e.members["renamed-db"]
	if actual.ID == "" || actual.HostConfig.NetworkMode != n.Name || actual.Mounts[0].Name != v.Name || len(e.volumes) != 1 || len(e.networks) != 1 {
		t.Fatal(actual)
	}
	if err = runCatalog(m, d, "remove", ServiceRequest{}); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(status.Volumes, m.ServiceStatus(context.Background(), d).Volumes) {
		t.Fatal("removed service lost retained volumes")
	}
}

func TestServiceObservationDuringOwnAndOtherOperations(t *testing.T) {
	m, _, d := catalogFixture(t)
	ctx := context.Background()
	if err := runCatalog(m, d, "install", ServiceRequest{}); err != nil {
		t.Fatal(err)
	}
	last := m.ServiceStatus(ctx, d)
	started := make(chan struct{})
	release := make(chan struct{})
	m.CheckServicePorts = func(ServicePlan, map[string]docker.Container) error { close(started); <-release; return nil }
	task, err := m.Tasks.Start(ctx, d.ID+"-recreate", m.ServiceWork(d, "recreate", ServiceRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { close(release); m.Tasks.Wait() }()
	<-started
	status := m.ServiceStatus(ctx, d)
	if status.Status != "busy" || !status.ObservationBusy || !status.MutationBusy || status.Operation == nil || status.Operation.TaskID != task.ID || status.Operation.Action != "recreate" || status.LastStatus != "running" || !status.ObservedAt.Equal(*last.ObservedAt) {
		t.Fatal(status)
	}
	other := d
	other.ID = "other"
	if r := m.ServiceStatus(ctx, other); r.Status != "not-installed" || !r.MutationBusy || r.ObservationBusy || r.Operation != nil {
		t.Fatal(r)
	}
}

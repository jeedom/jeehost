package deploy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jeedom/jeego/internal/atomicfile"
	"github.com/jeedom/jeego/internal/docker"
	"github.com/jeedom/jeego/internal/lock"
	"github.com/jeedom/jeego/internal/logs"
	"github.com/jeedom/jeego/internal/tasks"
)

type catalogEngine struct {
	*fakeEngine
	members        map[string]docker.Container
	networks       map[string]docker.Network
	calls          []string
	failCreate     string
	dieAfterCreate bool
	dieAfterRemove bool
	next           bool
	imageVolumes   map[string]struct{}
}

func (e *catalogEngine) Container(_ context.Context, name string) (docker.Container, error) {
	for _, c := range e.members {
		if c.ID == name || c.Name == "/"+name {
			return c, nil
		}
	}
	return docker.Container{}, docker.ErrNotFound
}
func (e *catalogEngine) Containers(context.Context) ([]docker.Container, error) {
	all := append([]docker.Container{}, e.others...)
	for _, c := range e.members {
		all = append(all, c)
	}
	return all, nil
}
func (e *catalogEngine) Network(_ context.Context, name string) (docker.Network, error) {
	n, ok := e.networks[name]
	if !ok {
		return n, docker.ErrNotFound
	}
	return n, nil
}
func (e *catalogEngine) CreateNetwork(_ context.Context, name string, labels map[string]string) error {
	e.networks[name] = docker.Network{Name: name, Driver: "bridge", Labels: labels}
	return nil
}
func (e *catalogEngine) CreateContainer(_ context.Context, name string, spec docker.Create) (string, error) {
	if e.failCreate == name {
		return "", errors.New("interrupted create")
	}
	e.creates++
	c := docker.Container{ID: fmt.Sprintf("%064x", e.creates+100), Name: "/" + name, Image: e.localImageID(spec.Image), Config: spec.ContainerConfig, HostConfig: spec.HostConfig}
	c.State.Status = "created"
	for _, v := range spec.HostConfig.Mounts {
		c.Mounts = append(c.Mounts, docker.Mount{Type: v.Type, Name: v.Source, Source: v.Source, Destination: v.Target, RW: !v.ReadOnly})
	}
	e.members[name] = c
	e.calls = append(e.calls, "create:"+name)
	if e.dieAfterCreate {
		e.dieAfterCreate = false
		return "", errors.New("lost create response")
	}
	return c.ID, nil
}
func (e *catalogEngine) Start(_ context.Context, id string) error {
	for name, c := range e.members {
		if c.ID == id {
			c.State.Running = true
			c.State.Status = "running"
			e.members[name] = c
			e.starts++
			e.calls = append(e.calls, "start:"+name)
			return nil
		}
	}
	return docker.ErrNotFound
}
func (e *catalogEngine) Stop(_ context.Context, id string) error {
	for name, c := range e.members {
		if c.ID == id {
			c.State.Running = false
			c.State.Status = "exited"
			e.members[name] = c
			e.stops++
			e.calls = append(e.calls, "stop:"+name)
			return nil
		}
	}
	return docker.ErrNotFound
}
func (e *catalogEngine) RemoveContainer(_ context.Context, id string) error {
	for name, c := range e.members {
		if c.ID == id {
			if c.State.Running {
				return errors.New("unsafe remove")
			}
			delete(e.members, name)
			e.removes++
			if e.dieAfterRemove {
				e.dieAfterRemove = false
				return errors.New("lost remove response")
			}
			return nil
		}
	}
	return docker.ErrNotFound
}
func (e *catalogEngine) ResolvePlatform(_ context.Context, _ string, _ string) (docker.Manifest, error) {
	e.platformCalls++
	if e.resolveErr != nil {
		return docker.Manifest{}, e.resolveErr
	}
	digest, id := "sha256:"+strings.Repeat("d", 64), testImageID
	if e.next {
		digest, id = e.nextDigest, e.nextImageID
	}
	return docker.Manifest{Digest: digest, ConfigDigest: id}, nil
}
func (e *catalogEngine) InspectImage(ctx context.Context, ref string) (docker.Image, error) {
	image, err := e.fakeEngine.InspectImage(ctx, ref)
	image.Config.Volumes = e.imageVolumes
	return image, err
}
func (e *catalogEngine) LogSnapshot(_ context.Context, id string, _ bool) (logs.Snapshot, error) {
	return logs.Snapshot{Logs: id}, nil
}
func catalogFixture(t *testing.T) (*Manager, *catalogEngine, ServiceManifest) {
	t.Helper()
	root := t.TempDir()
	m := New(tasks.New(filepath.Join(root, "state"), filepath.Join(root, "run")), "")
	m.ServiceCatalogPath = filepath.Join(root, "catalog")
	m.PollInterval = time.Millisecond
	m.Arch = "amd64"
	e := &catalogEngine{fakeEngine: &fakeEngine{arch: "amd64", volumes: map[string]docker.Volume{}, pulled: true, nextDigest: "sha256:" + strings.Repeat("e", 64), nextImageID: "sha256:" + strings.Repeat("f", 64)}, members: map[string]docker.Container{}, networks: map[string]docker.Network{}}
	m.Engine = func() (Engine, error) { return e, nil }
	m.CheckServicePorts = func(ServicePlan, map[string]docker.Container) error { return nil }
	raw := `{"schema_version":1,"id":"stack","name":"Test stack","parameters":[{"id":"port","label":"HTTP","type":"port","default":"8080"}],"containers":[{"id":"db","image":"docker.io/library/redis:7-alpine","mounts":[{"type":"volume","source":"data","target":"/data"}]},{"id":"app","image":"docker.io/library/nginx:alpine","depends_on":["db"],"ports":[{"container":80,"host":"{{port}}"}],"environment":{"BACKEND":"db:6379"}}]}`
	d, err := decodeService([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	return m, e, d
}
func runCatalog(m *Manager, d ServiceManifest, action string, r ServiceRequest) error {
	_, err := m.Tasks.Run(context.Background(), d.ID+"-"+action, m.ServiceWork(d, action, r))
	return err
}
func TestCatalogStackLifecycleAndConfiguration(t *testing.T) {
	m, e, d := catalogFixture(t)
	if err := runCatalog(m, d, "install", ServiceRequest{Parameters: map[string]string{"port": "8088"}}); err != nil {
		t.Fatal(err)
	}
	if len(e.members) != 2 || e.members["jeego-stack-app"].HostConfig.PortBindings["80/tcp"][0].HostPort != "8088" {
		t.Fatal(e.members)
	}
	if !reflect.DeepEqual(e.calls, []string{"create:jeego-stack-db", "start:jeego-stack-db", "create:jeego-stack-app", "start:jeego-stack-app"}) {
		t.Fatal(e.calls)
	}
	s, err := m.loadServiceState(d.ID)
	if err != nil || s.Pending != nil {
		t.Fatal(s, err)
	}
	volume := e.volumes["jeego-stack-data"]
	status := m.ServiceStatus(context.Background(), d)
	if status.Status != "running" || len(status.Containers) != 2 || status.Parameters["port"] != "8088" {
		t.Fatal(status)
	}
	for _, member := range status.Containers {
		if member.ContainerID == "" || member.ContainerID != e.members[member.Name].ID {
			t.Fatal("missing observed Docker identity", member)
		}
	}
	e.calls = nil
	if err = runCatalog(m, d, "configure", ServiceRequest{Parameters: map[string]string{"port": "8089"}}); err != nil {
		t.Fatal(err)
	}
	if e.calls[0] != "stop:jeego-stack-app" || e.calls[1] != "stop:jeego-stack-db" || e.members["jeego-stack-app"].HostConfig.PortBindings["80/tcp"][0].HostPort != "8089" {
		t.Fatal(e.calls, e.members)
	}
	creates := e.creates
	if err = runCatalog(m, d, "recreate", ServiceRequest{}); err != nil || e.creates != creates+2 {
		t.Fatal("recreate did not replace members", err, e.creates)
	}
	for _, action := range []string{"stop", "start", "restart", "remove", "install"} {
		if err = runCatalog(m, d, action, ServiceRequest{}); err != nil {
			t.Fatal(action, err)
		}
	}
	if !reflect.DeepEqual(volume, e.volumes["jeego-stack-data"]) || len(e.volumeRemoves) > 0 {
		t.Fatal("volume replaced")
	}
	log, err := m.ServiceLogSnapshot(context.Background(), d.ID, "app")
	if err != nil || log.Logs != e.members["jeego-stack-app"].ID {
		t.Fatal(log, err)
	}
}
func TestCatalogResumesLostCreateAndPartialReplacements(t *testing.T) {
	for _, failure := range []string{"create response", "second container", "remove response"} {
		t.Run(failure, func(t *testing.T) {
			m, e, d := catalogFixture(t)
			if failure == "remove response" {
				if err := runCatalog(m, d, "install", ServiceRequest{}); err != nil {
					t.Fatal(err)
				}
				e.dieAfterRemove = true
			} else if failure == "create response" {
				e.dieAfterCreate = true
			} else {
				e.failCreate = "jeego-stack-app"
			}
			action := "install"
			if failure == "remove response" {
				action = "update"
				e.next = true
			}
			if err := runCatalog(m, d, action, ServiceRequest{}); err == nil {
				t.Fatal("failure not exercised")
			}
			pending, err := m.loadServiceState(d.ID)
			if err != nil || pending.Pending == nil {
				t.Fatal(pending, err)
			}
			resolutions := e.platformCalls
			firstDB := e.members["jeego-stack-db"].ID
			e.failCreate = ""
			e.next = false
			if err := runCatalog(m, d, "recreate", ServiceRequest{}); err != nil {
				t.Fatal(err)
			}
			if e.platformCalls != resolutions {
				t.Fatal("resolved a new target during resume")
			}
			if failure != "remove response" && e.members["jeego-stack-db"].ID != firstDB {
				t.Fatal("already created database was replaced during resume")
			}
			after, err := m.loadServiceState(d.ID)
			if err != nil || after.Pending != nil || len(e.members) != 2 {
				t.Fatal(after, err)
			}
		})
	}
}
func TestCatalogDownloadFailureAndForeignResourcesPreserveMembers(t *testing.T) {
	m, e, d := catalogFixture(t)
	if err := runCatalog(m, d, "install", ServiceRequest{}); err != nil {
		t.Fatal(err)
	}
	e.pullErr = errors.New("offline")
	if err := runCatalog(m, d, "update", ServiceRequest{}); err == nil || e.stops != 0 {
		t.Fatal(err, e.stops)
	}
	e.pullErr = nil
	foreign := e.members["jeego-stack-app"]
	foreign.Config.Labels = map[string]string{}
	e.members["jeego-stack-app"] = foreign
	if err := runCatalog(m, d, "remove", ServiceRequest{}); err == nil || e.stops != 0 {
		t.Fatal("foreign member mutated", err)
	}
}
func TestCatalogMissingOrForeignVolumesAreNeverRecreated(t *testing.T) {
	for _, failure := range []string{"missing", "ownership"} {
		t.Run(failure, func(t *testing.T) {
			m, e, d := catalogFixture(t)
			if err := runCatalog(m, d, "install", ServiceRequest{}); err != nil {
				t.Fatal(err)
			}
			switch failure {
			case "missing":
				delete(e.volumes, "jeego-stack-data")
			case "ownership":
				v := e.volumes["jeego-stack-data"]
				v.Labels = nil
				e.volumes[v.Name] = v
			}
			if err := runCatalog(m, d, "recreate", ServiceRequest{}); err == nil || e.stops != 0 {
				t.Fatal("unsafe storage changed", err, e.stops)
			}
			if failure == "missing" {
				if _, ok := e.volumes["jeego-stack-data"]; ok {
					t.Fatal("lost data silently replaced")
				}
			}
		})
	}
}
func TestCatalogHistoryRevertAndPendingImageProtection(t *testing.T) {
	m, e, d := catalogFixture(t)
	if err := runCatalog(m, d, "install", ServiceRequest{}); err != nil {
		t.Fatal(err)
	}
	before, _ := m.loadServiceState(d.ID)
	e.next = true
	if err := runCatalog(m, d, "update", ServiceRequest{Versions: map[string]string{"app": "1.2"}}); err != nil {
		t.Fatal(err)
	}
	s, err := m.loadServiceState(d.ID)
	if err != nil || len(s.Current.Members[1].ImageHistory) != 1 || s.Current.Members[1].ImageHistory[0].Reference != before.Current.Members[1].Reference {
		t.Fatal(s, err)
	}
	target := before.Current.Members[1].PinnedImage
	if err = runCatalog(m, d, "revert", ServiceRequest{Container: "app", Image: target}); err != nil {
		t.Fatal(err)
	}
	s, _ = m.loadServiceState(d.ID)
	if s.Current.Members[1].PinnedImage != target || s.Current.Members[0].PinnedImage == target {
		t.Fatal("revert touched the wrong member", s)
	}
	if err = runCatalog(m, d, "revert", ServiceRequest{Container: "app", Image: "unknown"}); err == nil {
		t.Fatal("unrecorded image accepted")
	}
}
func TestServiceCatalogValidationAndPersistence(t *testing.T) {
	m, _, d := catalogFixture(t)
	builtins := len(m.Services())
	if err := os.MkdirAll(m.ServiceCatalogPath, 0700); err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(d)
	path := filepath.Join(m.ServiceCatalogPath, "stack.json")
	os.WriteFile(path, b, 0600)
	services := m.Services()
	if len(services) != builtins+1 || services[len(services)-1].ID != "stack" {
		t.Fatal(services)
	}
	if err := runCatalog(m, d, "install", ServiceRequest{}); err != nil {
		t.Fatal(err)
	}
	os.Remove(path)
	if services = m.Services(); len(services) != builtins+1 || services[len(services)-1].ID != "stack" {
		t.Fatal("removed descriptor orphaned stack", services)
	}
	os.WriteFile(path, []byte(`{"schema_version":1,"id":"bad","oops":true}`), 0600)
	if services = m.Services(); services[len(services)-1].Error == "" {
		t.Fatal("invalid description hidden")
	}
	if err := atomicfile.WriteJSON(m.serviceStatePath(d.ID), ServiceState{}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.loadServiceState(d.ID); err == nil {
		t.Fatal("invalid state accepted")
	}
}

func TestObservedCatalogReloadsLocalDefinitionsAndKeepsInstalledDefinition(t *testing.T) {
	m, _, d := catalogFixture(t)
	if err := os.MkdirAll(m.ServiceCatalogPath, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(m.ServiceCatalogPath, "stack.json")
	check := func(want string) {
		t.Helper()
		catalog, statuses := m.ObserveServiceCatalog(context.Background())
		if len(catalog) != len(statuses) {
			t.Fatal("catalogue and observations disagree", catalog, statuses)
		}
		found := false
		for i, service := range catalog {
			if service.ID != statuses[i].ID {
				t.Fatal("status does not match its definition", service.ID, statuses[i].ID)
			}
			if service.ID == d.ID {
				found = true
				if service.Name != want || statuses[i].Name != want {
					t.Fatal("definition and status are stale or inconsistent", service.Name, statuses[i].Name, want)
				}
			}
		}
		if !found {
			t.Fatal("local service missing")
		}
	}
	if err := atomicfile.WriteJSON(path, d); err != nil {
		t.Fatal(err)
	}
	check(d.Name)
	d.Name = "New local name"
	if err := atomicfile.WriteJSON(path, d); err != nil {
		t.Fatal(err)
	}
	check(d.Name)
	if err := runCatalog(m, d, "install", ServiceRequest{}); err != nil {
		t.Fatal(err)
	}
	changed := d
	changed.Name = "Do not apply to installed service"
	if err := atomicfile.WriteJSON(path, changed); err != nil {
		t.Fatal(err)
	}
	check(d.Name)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	check(d.Name)
}
func TestServiceRequestRejectsUnknownAndInvalidConfiguration(t *testing.T) {
	_, _, d := catalogFixture(t)
	for _, r := range []ServiceRequest{{Parameters: map[string]string{"unknown": "1"}}, {Parameters: map[string]string{"port": "0"}}, {Parameters: map[string]string{"port": "65536"}}, {Parameters: map[string]string{"port": "8080; touch /tmp/pwn"}}, {Versions: map[string]string{"unknown": "latest"}}, {Version: "latest"}, {Versions: map[string]string{"app": "evil.io/image:latest"}}, {Image: "x"}, {Container: "app"}} {
		if err := ValidateServiceRequest(d, "install", r); err == nil {
			t.Fatal(r)
		}
	}
	if err := ValidateServiceRequest(d, "shell", ServiceRequest{}); err == nil {
		t.Fatal("unknown action accepted")
	}
	for _, replace := range []struct{ old, new string }{{`"depends_on":["db"]`, `"depends_on":["app"]`}, {`"{{port}}"`, `"{{unknown}}"`}, {`"source":"data"`, `"source":"../data"`}, {`"target":"/data"`, `"target":"/"`}, {`"host":"{{port}}"`, `"host":"99999"`}} {
		b, _ := json.Marshal(d)
		modified := strings.ReplaceAll(string(b), replace.old, replace.new)
		if modified == string(b) {
			t.Fatal("fixture replacement missed", replace)
		}
		if _, err := decodeService([]byte(modified)); err == nil {
			t.Fatal("bad manifest accepted", modified)
		}
	}
}

func TestServicePortFailureDoesNotInterruptOldService(t *testing.T) {
	m, e, d := catalogFixture(t)
	if err := runCatalog(m, d, "install", ServiceRequest{}); err != nil {
		t.Fatal(err)
	}
	m.CheckServicePorts = func(ServicePlan, map[string]docker.Container) error { return errors.New("port occupied") }
	if err := runCatalog(m, d, "configure", ServiceRequest{Parameters: map[string]string{"port": "81"}}); err == nil || e.stops != 0 {
		t.Fatal(err, e.stops)
	}
	s, err := m.loadServiceState(d.ID)
	if err != nil || s.Pending != nil || s.Current.Parameters["port"] != "8080" {
		t.Fatal(s, err)
	}
}
func TestPendingServiceCanBeRemovedAndReconfigured(t *testing.T) {
	m, e, d := catalogFixture(t)
	e.failCreate = "jeego-stack-app"
	if err := runCatalog(m, d, "install", ServiceRequest{}); err == nil {
		t.Fatal("failure not exercised")
	}
	if err := runCatalog(m, d, "remove", ServiceRequest{}); err != nil {
		t.Fatal(err)
	}
	s, err := m.loadServiceState(d.ID)
	if err != nil || !s.Removed || s.Pending != nil || len(e.members) != 0 || len(e.volumeRemoves) > 0 {
		t.Fatal(s, err)
	}
	e.failCreate = ""
	if err = runCatalog(m, d, "install", ServiceRequest{Parameters: map[string]string{"port": "8081"}}); err != nil {
		t.Fatal(err)
	}
}
func TestRemovedServiceAcceptsNewManifestWithoutReplacingVolumes(t *testing.T) {
	m, e, d := catalogFixture(t)
	if err := runCatalog(m, d, "install", ServiceRequest{}); err != nil {
		t.Fatal(err)
	}
	volume := e.volumes["jeego-stack-data"]
	if err := runCatalog(m, d, "remove", ServiceRequest{}); err != nil {
		t.Fatal(err)
	}
	d.Containers = append(d.Containers, ServiceContainer{ID: "extra", Image: "docker.io/library/redis:7-alpine"})
	if err := runCatalog(m, d, "install", ServiceRequest{}); err != nil {
		t.Fatal(err)
	}
	if len(e.members) != 3 || !reflect.DeepEqual(e.volumes["jeego-stack-data"], volume) {
		t.Fatal(e.members, e.volumes)
	}
}
func TestServiceUpdatePersistsNewImageVolumes(t *testing.T) {
	m, e, d := catalogFixture(t)
	if err := runCatalog(m, d, "install", ServiceRequest{}); err != nil {
		t.Fatal(err)
	}
	e.next = true
	e.imageVolumes = map[string]struct{}{"/data": {}, "/cache": {}}
	if err := runCatalog(m, d, "update", ServiceRequest{Confirm: true}); err != nil {
		t.Fatal(err)
	}
	s, err := m.loadServiceState(d.ID)
	if err != nil {
		t.Fatal(err)
	}
	mounts := serviceMemberSpec(s, s.Current, 0).HostConfig.Mounts
	if len(mounts) != 2 || mounts[0].Source != "jeego-stack-data" || mounts[1].Target != "/cache" || mounts[1].VolumeOptions != nil {
		t.Fatalf("expected existing data mount and a new volume populated by the image: %+v", mounts)
	}
	volume := e.volumes[mounts[1].Source]
	if volume.Name == "" {
		t.Fatal("missing managed volume")
	}
	// Even if a later image stops declaring the path, keep the existing data.
	e.imageVolumes = nil
	if err := runCatalog(m, d, "update", ServiceRequest{Confirm: true}); err != nil {
		t.Fatal(err)
	}
	s, err = m.loadServiceState(d.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got := serviceMemberSpec(s, s.Current, 0).HostConfig.Mounts; !reflect.DeepEqual(got, mounts) || !reflect.DeepEqual(e.volumes[volume.Name], volume) {
		t.Fatalf("update changed the persistent mounts: %+v", got)
	}
}

type catalogDiskEngine struct {
	*catalogEngine
	usage docker.DiskUsage
}

func (e *catalogDiskEngine) DiskUsage(context.Context) (docker.DiskUsage, error) { return e.usage, nil }
func (e *catalogDiskEngine) RemoveImage(context.Context, string) error           { return nil }
func TestServiceStorageProtectsCurrentHistoryAndPendingImages(t *testing.T) {
	m, e, d := catalogFixture(t)
	if err := runCatalog(m, d, "install", ServiceRequest{}); err != nil {
		t.Fatal(err)
	}
	e.next = true
	if err := runCatalog(m, d, "update", ServiceRequest{}); err != nil {
		t.Fatal(err)
	}
	e.nextDigest = "sha256:" + strings.Repeat("1", 64)
	e.nextImageID = "sha256:" + strings.Repeat("2", 64)
	e.failCreate = "jeego-stack-app"
	if err := runCatalog(m, d, "update", ServiceRequest{}); err == nil {
		t.Fatal("failure not exercised")
	}
	repository := Repository(d.Containers[0].Image)
	disk := &catalogDiskEngine{catalogEngine: e, usage: docker.DiskUsage{Images: []docker.DiskImage{diskImage("b", repository), diskImage("f", repository), diskImage("2", repository), diskImage("3", repository)}}}
	m.Engine = func() (Engine, error) { return disk, nil }
	report, err := m.Storage(context.Background())
	if err != nil || len(report.Candidates) != 1 || report.Candidates[0].ID != diskID("3") {
		t.Fatal(report, err)
	}
}
func TestServiceExampleManifestIsValid(t *testing.T) {
	b, err := os.ReadFile("testdata/redis-replica.json")
	if err != nil {
		t.Fatal(err)
	}
	d, err := decodeService(b)
	if err != nil || len(d.Containers) != 2 {
		t.Fatal(d, err)
	}
}

func TestServiceLockContentionIsNotAServiceError(t *testing.T) {
	m, _, d := catalogFixture(t)
	held, err := lock.Acquire(m.Tasks.LockPath)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	status := m.ServiceStatus(context.Background(), d)
	if status.Status != "busy" || !status.ObservationBusy || status.Error != "" {
		t.Fatal(status)
	}
	broker := m.MosquittoStatus(context.Background())
	if broker.Status != "busy" || !broker.ObservationBusy || broker.Error != "" {
		t.Fatal(broker)
	}
}
func TestRemovedServiceRefusesImplicitRecreation(t *testing.T) {
	m, e, d := catalogFixture(t)
	if err := runCatalog(m, d, "install", ServiceRequest{}); err != nil {
		t.Fatal(err)
	}
	if err := runCatalog(m, d, "remove", ServiceRequest{}); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(m.serviceStatePath(d.ID))
	if err != nil {
		t.Fatal(err)
	}
	pulls, creates, platform := e.pulls, e.creates, e.platformCalls
	requests := map[string]ServiceRequest{
		"update": {}, "recreate": {}, "configure": {Parameters: map[string]string{"port": "8090"}},
		"start": {}, "restart": {}, "revert": {Container: "app", Image: "docker.io/library/nginx@sha256:" + strings.Repeat("a", 64)},
	}
	for action, request := range requests {
		if err := runCatalog(m, d, action, request); err == nil || !strings.Contains(err.Error(), "service retiré") {
			t.Fatal(action, err)
		}
	}
	after, err := os.ReadFile(m.serviceStatePath(d.ID))
	if err != nil || string(after) != string(before) || e.pulls != pulls || e.creates != creates || e.platformCalls != platform || len(e.members) != 0 {
		t.Fatal("removed service changed", err, e.pulls, e.creates, len(e.members))
	}
	for _, action := range []string{"stop", "remove"} {
		if err := runCatalog(m, d, action, ServiceRequest{}); err != nil {
			t.Fatal(action, err)
		}
	}
	if s, err := m.loadServiceState(d.ID); err != nil || !s.Removed {
		t.Fatal(s, err)
	}
}
func TestServiceStatusUsesInstalledDefinitionWhenCatalogChanges(t *testing.T) {
	m, _, d := catalogFixture(t)
	if err := runCatalog(m, d, "install", ServiceRequest{}); err != nil {
		t.Fatal(err)
	}
	changed := d
	changed.Containers = append([]ServiceContainer{{ID: "extra", Image: "docker.io/library/redis:7-alpine"}}, d.Containers...)
	status := m.ServiceStatus(context.Background(), changed)
	if status.Status != "running" || len(status.Containers) != 2 || status.Containers[0].ID != "db" || status.Containers[1].ID != "app" {
		t.Fatal(status)
	}
}
func TestServiceCatalogObservationSharesOneEngine(t *testing.T) {
	m, e, d := catalogFixture(t)
	if err := runCatalog(m, d, "install", ServiceRequest{}); err != nil {
		t.Fatal(err)
	}
	opened := 0
	m.Engine = func() (Engine, error) { opened++; return e, nil }
	_, statuses := m.ObserveServiceCatalog(context.Background())
	found := false
	for _, status := range statuses {
		if status.ID == d.ID {
			found = status.Status == "running" && len(status.Containers) == 2
		}
	}
	if !found || opened != 1 {
		t.Fatal("engine opened per service", opened, statuses)
	}
}

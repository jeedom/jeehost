package deploy

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jeedom/jeego/internal/atomicfile"
	"github.com/jeedom/jeego/internal/docker"
	"github.com/jeedom/jeego/internal/tasks"
)

type brokerEngine struct {
	*fakeEngine
	networks                     map[string]docker.Network
	broker                       *docker.Container
	dataPath                     string
	createFailure, removeFailure bool
	loseCreateResponse           bool
}

func (e *brokerEngine) Network(_ context.Context, name string) (docker.Network, error) {
	n, ok := e.networks[name]
	if !ok {
		return n, docker.ErrNotFound
	}
	return n, nil
}
func (e *brokerEngine) CreateNetwork(_ context.Context, name string, labels map[string]string) error {
	e.networks[name] = docker.Network{Name: name, Driver: "bridge", Labels: labels}
	return nil
}

func (e *brokerEngine) ResolvePlatform(ctx context.Context, ref, arch string) (docker.Manifest, error) {
	if ref == MosquittoImage && e.nextDigest != "" {
		e.platformCalls++
		return docker.Manifest{Digest: e.nextDigest, ConfigDigest: e.nextImageID}, nil
	}
	return e.fakeEngine.ResolvePlatform(ctx, ref, arch)
}

func (e *brokerEngine) Container(ctx context.Context, name string) (docker.Container, error) {
	if name != MosquittoName {
		return e.fakeEngine.Container(ctx, name)
	}
	if e.broker == nil {
		return docker.Container{}, docker.ErrNotFound
	}
	return *e.broker, nil
}
func (e *brokerEngine) Containers(ctx context.Context) ([]docker.Container, error) {
	all, err := e.fakeEngine.Containers(ctx)
	if e.broker != nil {
		all = append(all, *e.broker)
	}
	return all, err
}
func (e *brokerEngine) CreateVolume(ctx context.Context, name string, labels map[string]string) error {
	if err := e.fakeEngine.CreateVolume(ctx, name, labels); err != nil {
		return err
	}
	v := e.volumes[name]
	v.Mountpoint = e.dataPath
	e.volumes[name] = v
	return nil
}
func (e *brokerEngine) CreateContainer(_ context.Context, name string, spec docker.Create) (string, error) {
	if e.createFailure {
		return "", errors.New("create interrupted")
	}
	e.creates++
	c := docker.Container{ID: fmt.Sprintf("%064x", e.creates+100), Name: "/" + name, Image: e.localImageID(spec.Image), Config: spec.ContainerConfig, HostConfig: spec.HostConfig}
	c.State.Status = "created"
	for _, mount := range spec.HostConfig.Mounts {
		actual := docker.Mount{Type: mount.Type, Source: mount.Source, Destination: mount.Target, RW: !mount.ReadOnly}
		if mount.Type == "volume" {
			actual.Name = mount.Source
		}
		c.Mounts = append(c.Mounts, actual)
	}
	e.broker = &c
	if e.loseCreateResponse {
		e.loseCreateResponse = false
		return "", errors.New("lost create response")
	}
	return c.ID, nil
}
func (e *brokerEngine) Start(context.Context, string) error {
	e.starts++
	e.broker.State.Running = true
	e.broker.State.Status = "running"
	return nil
}
func (e *brokerEngine) Stop(context.Context, string) error {
	e.stops++
	e.broker.State.Running = false
	e.broker.State.Status = "exited"
	return nil
}
func (e *brokerEngine) Restart(context.Context, string) error {
	e.restarts++
	e.broker.State.Running = true
	e.broker.State.Status = "running"
	return nil
}
func (e *brokerEngine) RemoveContainer(context.Context, string) error {
	if e.removeFailure {
		return errors.New("remove interrupted")
	}
	if e.broker.State.Running {
		return errors.New("remove while running")
	}
	e.removes++
	e.broker = nil
	return nil
}

const MosquittoImage = legacyMosquittoImage

func mqttFixture(t *testing.T) (ServiceManifest, []byte) {
	t.Helper()
	data, err := os.ReadFile("testdata/mqtt2-mosquitto.json")
	if err != nil {
		t.Fatal(err)
	}
	definition, err := parseService(data)
	if err != nil {
		t.Fatal(err)
	}
	definition.Plugin = "mqtt2"
	return definition, data
}

func setupBroker(t *testing.T) (*Manager, *brokerEngine, State) {
	t.Helper()
	base := t.TempDir()
	m := New(tasks.New(filepath.Join(base, "state"), filepath.Join(base, "run")), "")
	m.Arch = "amd64" // Match fakeEngine’s deterministic image/platform fixtures.
	m.PollInterval = time.Millisecond
	m.PrepareServiceData = func(string) error { return nil }
	m.CheckServicePorts = func(ServicePlan, map[string]docker.Container) error { return nil }
	s := State{SchemaVersion: 1, ID: strings.Repeat("a", 32), Settings: DefaultSettings(), Phase: "ready", PinnedImage: Repository(DefaultImage) + "@" + testDigest, ImageID: testImageID, ContainerID: strings.Repeat("c", 64), Mode: "manual", Desired: "stopped"}
	if err := SaveState(m.StatePath, s); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(base, "html")
	for _, path := range []string{"plugins/mqtt2/data", "plugins/mqtt2/core/config"} {
		if err := os.MkdirAll(filepath.Join(root, path), 0755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "plugins/mqtt2/data/mosquitto.conf"), []byte(mqttConfigHeader+"listener 1883\n"), 0640); err != nil {
		t.Fatal(err)
	}
	e := &brokerEngine{fakeEngine: &fakeEngine{arch: "amd64", pulled: true, volumes: map[string]docker.Volume{}}, dataPath: filepath.Join(base, "mqtt-data"), networks: map[string]docker.Network{}}
	if err := os.MkdirAll(e.dataPath, 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{HTMLVolume, SQLVolume} {
		e.volumes[name] = docker.Volume{Name: name, Driver: "local", Labels: labels(s.ID, volumeRole(name)), Mountpoint: root}
	}
	m.Engine = func() (Engine, error) { return e, nil }
	_, data := mqttFixture(t)
	if err := m.RegisterPluginService("mqtt2", "mosquitto", data); err != nil {
		t.Fatal(err)
	}
	return m, e, s
}

func runBroker(m *Manager, action string) error {
	_, err := m.Tasks.Run(context.Background(), "mosquitto-"+action, m.MosquittoWork(action))
	return err
}

func TestMosquittoLifecyclePreservesDataAndAllowsSharedStorage(t *testing.T) {
	m, e, jeedom := setupBroker(t)
	if err := runBroker(m, "install"); err != nil {
		t.Fatal(err)
	}
	if r := m.MosquittoStatus(context.Background()); r.Status != "running" || !r.ConfigReady {
		t.Fatal(r)
	}
	if got := e.broker.Config.Cmd[2]; got != "/mosquitto/config/mosquitto.conf" {
		t.Fatalf("unexpected Mosquitto configuration path: %s", got)
	}
	if err := m.checkStorage(context.Background(), e, jeedom); err != nil {
		t.Fatal("legitimate read-only sharing rejected", err)
	}
	if err := m.resetStorage(context.Background(), e, jeedom.ID, false); err != nil {
		t.Fatal("shared config blocked reset", err)
	}
	e.broker.Mounts[0].RW = true
	if err := m.checkStorage(context.Background(), e, jeedom); err != nil {
		t.Fatal("writable config blocked Jeedom", err)
	}
	// Seule l’identité du broker est contrôlée : un montage de configuration
	// modifié hors Jeego ne bloque plus ses actions, une recréation le rétablit.
	if err := runBroker(m, "stop"); err != nil {
		t.Fatal("configuration drift blocked stop", err)
	}
	e.broker.Mounts[0].RW = false
	for i := range e.broker.Mounts {
		if e.broker.Mounts[i].Destination != "/mosquitto/data" {
			continue
		}
		e.broker.Mounts[i].Name = "foreign-data"
		if err := runBroker(m, "start"); err == nil {
			t.Fatal("foreign data volume accepted")
		}
		e.broker.Mounts[i].Name = MosquittoVolume
	}
	volume := e.volumes[MosquittoVolume]
	e.others = []docker.Container{{ID: "other", Mounts: []docker.Mount{
		{Type: "volume", Name: MosquittoVolume, RW: true},
		{Type: "bind", Source: "/", Destination: "/host", RW: true},
	}}}
	if err := os.WriteFile(filepath.Join(e.dataPath, "mosquitto.db"), []byte("retained-data"), 0600); err != nil {
		t.Fatal(err)
	}
	pinned, _ := m.loadMosquitto()
	for _, action := range []string{"stop", "start", "restart", "recreate", "remove", "install"} {
		if err := runBroker(m, action); err != nil {
			t.Fatal(action, err)
		}
	}
	after, _ := m.loadMosquitto()
	if after.ID != pinned.ID || after.PinnedImage != pinned.PinnedImage || e.volumes[MosquittoVolume].Labels["io.jeego.instance"] != volume.Labels["io.jeego.instance"] {
		t.Fatal("service identity or image changed")
	}
	data, err := os.ReadFile(filepath.Join(e.dataPath, "mosquitto.db"))
	if err != nil || string(data) != "retained-data" || len(e.volumeRemoves) != 0 {
		t.Fatal("data changed", err)
	}
}

func TestMosquittoCanRecreateContainerWithLegacyMounts(t *testing.T) {
	m, e, _ := setupBroker(t)
	if err := runBroker(m, "install"); err != nil {
		t.Fatal(err)
	}
	oldID := e.broker.ID
	e.broker.Config.Cmd = []string{"/usr/sbin/mosquitto", "-c", "/var/www/html/plugins/mqtt2/data/mosquitto.conf"}
	for i := range e.broker.Mounts {
		switch e.broker.Mounts[i].Destination {
		case "/mosquitto/config":
			e.broker.Mounts[i].Destination = "/var/www/html/plugins/mqtt2/data"
		case "/mosquitto/certs":
			e.broker.Mounts[i].Destination = "/var/www/html/plugins/mqtt2/core/config"
		}
	}
	if err := runBroker(m, "recreate"); err != nil {
		t.Fatal(err)
	}
	if e.broker.ID == oldID || e.broker.Config.Cmd[2] != "/mosquitto/config/mosquitto.conf" {
		t.Fatal("recreation did not apply the current configuration path")
	}
	for _, mount := range e.broker.Mounts {
		switch mount.Source {
		case filepath.Join(e.volumes[HTMLVolume].Mountpoint, "plugins/mqtt2/data"):
			if mount.Destination != "/mosquitto/config" || mount.RW {
				t.Fatalf("unexpected configuration mount: %+v", mount)
			}
		case filepath.Join(e.volumes[HTMLVolume].Mountpoint, "plugins/mqtt2/core/config"):
			if mount.Destination != "/mosquitto/certs" || mount.RW {
				t.Fatalf("unexpected cloud certificate mount: %+v", mount)
			}
		}
	}
}

func TestMosquittoUpdateResumesPinnedTargetAndPullFailureKeepsBroker(t *testing.T) {
	m, e, _ := setupBroker(t)
	if err := runBroker(m, "install"); err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(e.volumes[HTMLVolume].Mountpoint, "plugins/mqtt2/data/mosquitto.conf")
	if err := os.Remove(configPath); err != nil {
		t.Fatal(err)
	}
	pulls := e.pulls
	if err := runBroker(m, "update"); err == nil || e.pulls != pulls || e.stops != 0 {
		t.Fatal("missing configuration did not block the update before changing the service", err)
	}
	config := "listener 1883\n"
	if err := os.WriteFile(configPath, []byte(config), 0640); err != nil {
		t.Fatal(err)
	}
	if r := m.MosquittoStatus(context.Background()); r.Status != "running" || !r.ConfigReady {
		t.Fatal("installed broker should accept configuration without the setup marker", r)
	}
	e.pullErr = errors.New("offline")
	if err := runBroker(m, "update"); err == nil || !e.broker.State.Running || e.stops != 0 {
		t.Fatal("failed download stopped broker", err)
	}
	e.pullErr = nil
	e.nextDigest, e.nextImageID = "sha256:"+strings.Repeat("e", 64), "sha256:"+strings.Repeat("f", 64)
	// An interruption must reuse the saved new target without another lookup.
	e.removeFailure = true
	if err := runBroker(m, "update"); err == nil {
		t.Fatal("expected interruption")
	}
	s, err := m.loadMosquitto()
	if err != nil || s.Replacement == nil {
		t.Fatal("target not saved", s, err)
	}
	calls := e.platformCalls
	e.removeFailure = false
	if err := runBroker(m, "update"); err != nil {
		t.Fatal(err)
	}
	if e.platformCalls != calls {
		t.Fatal("resume resolved a different target")
	}
	if !e.broker.State.Running || e.broker.Image != e.nextImageID {
		t.Fatal("broker did not restart on the saved new image")
	}
	if data, err := os.ReadFile(configPath); err != nil || string(data) != config {
		t.Fatal("image update changed the broker configuration", err)
	}
}

func TestMosquittoRefusesForeignResourcesAndMissingInitializedData(t *testing.T) {
	m, e, _ := setupBroker(t)
	e.broker = &docker.Container{ID: strings.Repeat("d", 64), Name: "/" + MosquittoName}
	if err := runBroker(m, "install"); err == nil || e.pulls != 0 || e.stops != 0 {
		t.Fatal("foreign container modified", err)
	}
	e.broker = nil
	if err := runBroker(m, "install"); err != nil {
		t.Fatal(err)
	}
	if err := runBroker(m, "remove"); err != nil {
		t.Fatal(err)
	}
	delete(e.volumes, MosquittoVolume)
	if err := runBroker(m, "install"); err == nil || e.broker != nil {
		t.Fatal("lost data recreated silently", err)
	}
	s, err := m.loadMosquitto()
	if err != nil {
		t.Fatal(err)
	}
	s.ConfigRoot = "/"
	if err := atomicfile.WriteJSON(m.mosquittoPath(), s); err != nil {
		t.Fatal(err)
	}
	if err := runBroker(m, "install"); err == nil {
		t.Fatal("invalid state accepted")
	}
}

func TestMQTTIntegrationReportsCommonServiceContainerShape(t *testing.T) {
	m, f, _ := setupBroker(t)
	if err := runBroker(m, "install"); err != nil {
		t.Fatal(err)
	}
	var definition ServiceDefinition
	for _, d := range m.Services() {
		if d.ID == "mosquitto" {
			definition = d
			break
		}
	}
	if definition.Definition == nil || definition.SetupHint == "" {
		t.Fatal("missing integration metadata", definition)
	}
	status := definition.Status(context.Background())
	if len(status.Containers) != 1 || status.Containers[0].ID != definition.Definition.Containers[0].ID || status.Containers[0].Status != "running" || status.Containers[0].ContainerID != f.broker.ID || status.Containers[0].PinnedImage != status.PinnedImage {
		t.Fatal("service renderer needs a special case", status)
	}
}

func TestRemovedMosquittoRequiresExplicitReinstall(t *testing.T) {
	m, e, _ := setupBroker(t)
	if err := runBroker(m, "install"); err != nil {
		t.Fatal(err)
	}
	if err := runBroker(m, "remove"); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(m.mosquittoPath())
	if err != nil {
		t.Fatal(err)
	}
	pulls, creates, platform := e.pulls, e.creates, e.platformCalls
	for _, action := range []string{"start", "restart", "update", "recreate", "configure"} {
		if err := runBroker(m, action); err == nil || !strings.Contains(err.Error(), "Mosquitto retiré") {
			t.Fatal(action, err)
		}
	}
	for _, action := range []string{"stop", "remove"} {
		if err := runBroker(m, action); err != nil {
			t.Fatal(action, err)
		}
	}
	after, err := os.ReadFile(m.mosquittoPath())
	if err != nil || string(after) != string(before) || e.pulls != pulls || e.creates != creates || e.platformCalls != platform || e.broker != nil {
		t.Fatal("removed broker changed", err)
	}
	if err := runBroker(m, "install"); err != nil || e.broker == nil || !e.broker.State.Running {
		t.Fatal("reinstall failed", err)
	}
}

func TestMosquittoRemoveRecordsContainerDeletedOutsideJeego(t *testing.T) {
	m, e, _ := setupBroker(t)
	if err := runBroker(m, "install"); err != nil {
		t.Fatal(err)
	}
	e.broker = nil
	if err := runBroker(m, "stop"); err == nil {
		t.Fatal("stop of a missing broker accepted")
	}
	stops, removes := e.stops, e.removes
	if err := runBroker(m, "remove"); err != nil {
		t.Fatal(err)
	}
	s, err := m.loadMosquitto()
	if err != nil || !s.isRemoved() || s.ContainerID != "" || s.Replacement != nil || e.stops != stops || e.removes != removes {
		t.Fatal(s, err)
	}
	if r := m.MosquittoStatus(context.Background()); !r.Removed || r.Installed {
		t.Fatal(r)
	}
}

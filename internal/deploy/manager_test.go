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

	"github.com/jeedom/jeehost/internal/atomicfile"
	"github.com/jeedom/jeehost/internal/docker"
	"github.com/jeedom/jeehost/internal/lock"
	"github.com/jeedom/jeehost/internal/tasks"
)

var testDigest = "sha256:" + strings.Repeat("a", 64)
var testImageID = "sha256:" + strings.Repeat("b", 64)

type trackedEngine struct {
	Engine
	closes int
}

func (e *trackedEngine) Close() { e.closes++ }

func TestEngineConnectionOwnership(t *testing.T) {
	failure := errors.New("Docker unavailable")
	for _, scenario := range []string{"factory failure", "negotiation failure", "connected"} {
		t.Run(scenario, func(t *testing.T) {
			f := &fakeEngine{}
			engine := &trackedEngine{Engine: f}
			m := &Manager{Engine: func() (Engine, error) {
				if scenario == "factory failure" {
					return nil, failure
				}
				return engine, nil
			}}
			if scenario == "negotiation failure" {
				f.negotiateErr = failure
			}
			connected, version, err := m.connectEngine(context.Background())
			if scenario == "connected" {
				if err != nil || connected != engine || engine.closes != 0 || version.Version == "" {
					t.Fatal(connected, version, err, engine.closes)
				}
				connected.Close()
			} else if connected != nil || !errors.Is(err, failure) {
				t.Fatal(connected, err)
			}
			wantCloses := 1
			if scenario == "factory failure" {
				wantCloses = 0
			}
			if engine.closes != wantCloses {
				t.Fatalf("client closed %d times, want %d", engine.closes, wantCloses)
			}
		})
	}
}

type fakeEngine struct {
	afterVolumeCreate                func(string)
	stopAfter                        func()
	imageStore                       string
	nextDigest, nextImageID          string
	resolveErr, removeErr, createErr error
	removes, platformCalls           int
	createAfter                      func()
	startAfter                       func()
	afterRemove                      func()
	afterVolumeRemove                func(string)
	volumeRemoves                    []string
	volumeRemoveErr                  error

	arch                                                   string
	volumes                                                map[string]docker.Volume
	container                                              *docker.Container
	others                                                 []docker.Container
	resolveCalls, pulls, creates, starts                   int
	pulled, badHealth, unhealthy                           bool
	pullErr, inspectErr                                    error
	stops, restarts, policies                              int
	startErr, restartErr, stopErr, policyErr, negotiateErr error
	statsCalls                                             int
	resources                                              docker.Resources
	statsErr                                               error
}

func (f *fakeEngine) Close() {}
func (f *fakeEngine) Negotiate(context.Context) (docker.Version, error) {
	return docker.Version{Version: "29.8.2", Os: "linux", Arch: "amd64", APIVersion: "1.55"}, f.negotiateErr
}
func (f *fakeEngine) Info(context.Context) (docker.Info, error) {
	return docker.Info{OSType: "linux", DockerRootDir: "/var/lib/docker"}, nil
}
func (f *fakeEngine) Resolve(context.Context, string) (docker.Distribution, error) {
	f.resolveCalls++
	var d docker.Distribution
	d.Descriptor.Digest = testDigest
	d.Platforms = []docker.Platform{{OS: "linux", Architecture: f.arch}}
	return d, nil
}
func (f *fakeEngine) ResolvePlatform(_ context.Context, ref, arch string) (docker.Manifest, error) {
	f.platformCalls++
	if f.resolveErr != nil {
		return docker.Manifest{}, f.resolveErr
	}
	if arch != f.arch {
		return docker.Manifest{}, errors.New("missing platform")
	}
	digest, id := "sha256:"+strings.Repeat("d", 64), testImageID
	if f.nextDigest != "" && (ref == DefaultImage || strings.HasSuffix(ref, "@"+f.nextDigest)) {
		digest, id = f.nextDigest, f.nextImageID
	}
	index := testDigest
	if strings.HasSuffix(ref, "@"+digest) {
		index = ""
	}
	return docker.Manifest{Digest: digest, ConfigDigest: id, IndexDigest: index}, nil
}

func (f *fakeEngine) localImageID(ref string) string {
	digest, config := "sha256:"+strings.Repeat("d", 64), testImageID
	if f.nextDigest != "" && strings.HasSuffix(ref, "@"+f.nextDigest) {
		digest, config = f.nextDigest, f.nextImageID
	}
	switch f.imageStore {
	case "index":
		if strings.HasSuffix(ref, "@"+testDigest) {
			return testDigest
		}
		return digest
	case "manifest":
		return digest
	default:
		return config
	}
}
func (f *fakeEngine) RemoveContainer(_ context.Context, id string) error {
	if f.removeErr != nil {
		return f.removeErr
	}
	if f.container == nil || f.container.ID != id || f.container.State.Running || f.container.State.Restarting {
		return errors.New("unsafe remove")
	}
	f.removes++
	f.container = nil
	if f.afterRemove != nil {
		f.afterRemove()
	}
	return nil
}
func (f *fakeEngine) Pull(_ context.Context, _, _ string, report func(string) error) error {
	f.pulls++
	if report != nil {
		if err := report("Image : 1 couche détectée · Téléchargement : 50 % (10 Mio / 20 Mio)"); err != nil {
			return err
		}
	}
	if f.pullErr != nil {
		return f.pullErr
	}
	f.pulled = true
	return nil
}
func (f *fakeEngine) PullInstall(ctx context.Context, ref, arch string, report func(string, int) error) error {
	return f.Pull(ctx, ref, arch, func(message string) error { return report(message, 25) })
}
func (f *fakeEngine) InspectImage(_ context.Context, ref string) (docker.Image, error) {
	var d docker.Image
	if !f.pulled {
		return d, docker.ErrNotFound
	}
	d.ID = f.localImageID(ref)
	d.Os = "linux"
	d.Architecture = "amd64"
	if !f.badHealth {
		d.Config.Healthcheck.Test = []string{"CMD", "/usr/local/bin/jeedom-healthcheck"}
	}
	return d, nil
}
func (f *fakeEngine) Volume(ctx context.Context, name string) (docker.Volume, error) {
	v, ok := f.volumes[name]
	if !ok {
		return v, docker.ErrNotFound
	}
	return v, nil
}
func (f *fakeEngine) CreateVolume(ctx context.Context, name string, labels map[string]string) error {
	f.volumes[name] = docker.Volume{Name: name, Driver: "local", Labels: labels}
	if f.afterVolumeCreate != nil {
		f.afterVolumeCreate(name)
	}
	return nil
}
func (f *fakeEngine) RemoveVolume(ctx context.Context, name string) error {
	if f.volumeRemoveErr != nil {
		return f.volumeRemoveErr
	}
	all, _ := f.Containers(ctx)
	for _, c := range all {
		for _, mount := range c.Mounts {
			if mount.Name == name {
				return errors.New("volume busy")
			}
		}
	}
	if _, ok := f.volumes[name]; !ok {
		return docker.ErrNotFound
	}
	delete(f.volumes, name)
	f.volumeRemoves = append(f.volumeRemoves, name)
	if f.afterVolumeRemove != nil {
		f.afterVolumeRemove(name)
	}
	return nil
}
func (f *fakeEngine) Container(context.Context, string) (docker.Container, error) {
	if f.inspectErr != nil {
		return docker.Container{}, f.inspectErr
	}
	if f.container == nil {
		return docker.Container{}, docker.ErrNotFound
	}
	return *f.container, nil
}
func (f *fakeEngine) Stats(context.Context, string) (docker.Resources, error) {
	f.statsCalls++
	return f.resources, f.statsErr
}
func (f *fakeEngine) Containers(context.Context) ([]docker.Container, error) {
	r := append([]docker.Container{}, f.others...)
	if f.container != nil {
		r = append(r, *f.container)
	}
	return r, nil
}
func (f *fakeEngine) CreateContainer(ctx context.Context, name string, c docker.Create) (string, error) {
	if f.createErr != nil {
		return "", f.createErr
	}
	f.creates++
	imageID := f.localImageID(c.Image)
	d := docker.Container{ID: fmt.Sprintf("%064x", f.creates), Name: "/" + name, Image: imageID, Config: c.ContainerConfig, HostConfig: c.HostConfig}
	for _, v := range c.HostConfig.Mounts {
		d.Mounts = append(d.Mounts, docker.Mount{Type: "volume", Name: v.Source, Destination: v.Target, RW: true})
	}
	f.container = &d
	if f.createAfter != nil {
		f.createAfter()
	}
	return d.ID, nil
}
func (f *fakeEngine) Start(context.Context, string) error {
	f.starts++
	if f.startErr != nil {
		return f.startErr
	}
	f.container.State.Running = true
	f.container.State.Status = "running"
	f.container.State.Health.Status = "healthy"
	if f.unhealthy {
		f.container.State.Health.Status = "unhealthy"
	}
	if f.startAfter != nil {
		f.startAfter()
	}
	return nil
}
func (f *fakeEngine) Stop(context.Context, string) error {
	f.stops++
	if f.stopErr != nil {
		return f.stopErr
	}
	f.container.State.Running, f.container.State.Restarting, f.container.State.Status = false, false, "exited"
	if f.stopAfter != nil {
		f.stopAfter()
	}
	return nil
}
func (f *fakeEngine) Restart(ctx context.Context, id string) error {
	f.restarts++
	if f.restartErr != nil {
		return f.restartErr
	}
	f.container.State.Health.Status = "healthy"
	f.container.State.Running = true
	return nil
}
func (f *fakeEngine) SetRestartPolicy(ctx context.Context, id string, p docker.RestartPolicy) error {
	f.policies++
	if f.policyErr != nil {
		return f.policyErr
	}
	f.container.HostConfig.RestartPolicy = p
	return nil
}
func fixture(t *testing.T) (*Manager, *fakeEngine) {
	t.Helper()
	root := t.TempDir()
	m := New(tasks.New(filepath.Join(root, "state"), filepath.Join(root, "run")), "")
	f := &fakeEngine{arch: "amd64", volumes: map[string]docker.Volume{}}
	m.Arch = "amd64"
	m.BootID = func() (string, error) { return testBootID, nil }
	m.SettingsPath = filepath.Join(root, "etc", "jeedom.json")
	m.StatePath = filepath.Join(root, "state", "deployment.json")
	m.Engine = func() (Engine, error) { return f, nil }
	m.EnsureDocker = func(context.Context, func(string) error) error { return nil }
	m.CheckSpace = func(string) error { return nil }
	m.CheckPort = func() error { return nil }
	m.ExtraBinds = []string{"/dev:/dev:rw"}
	m.PollInterval = time.Millisecond
	return m, f
}
func run(t *testing.T, m *Manager) {
	t.Helper()
	if _, e := m.Run(context.Background(), nil); e != nil {
		t.Fatal(e)
	}
}
func TestInstallIsIdempotentAndUsesPinnedImage(t *testing.T) {
	m, f := fixture(t)
	run(t, m)
	items, err := m.Tasks.List()
	if err != nil || len(items) != 1 || !strings.Contains(strings.Join(items[0].Logs, "\n"), "Téléchargement : 50 %") {
		t.Fatal("image progress missing from task history", items, err)
	}
	state, e := LoadState(m.StatePath)
	if e != nil || state.Phase != "ready" || state.InstalledAt == nil {
		t.Fatal(state, e)
	}
	run(t, m)
	if f.creates != 1 || f.starts != 1 || f.pulls != 1 || f.resolveCalls != 1 || len(f.volumes) != 2 {
		t.Fatal(f)
	}
	if f.container.Config.Image != state.PinnedImage || f.container.HostConfig.RestartPolicy.Name != "on-failure" || f.container.HostConfig.RestartPolicy.MaximumRetryCount != DockerRetries || f.container.Config.StopTimeout != 90 {
		t.Fatal(f.container)
	}
	if report := m.Observe(context.Background()); report.Health != "healthy" || report.State.ID != state.ID {
		t.Fatal(report)
	}
}

func TestObserveHealthSkipsTelemetry(t *testing.T) {
	m, f := fixture(t)
	run(t, m)
	before := f.statsCalls
	if r := m.ObserveHealth(context.Background()); r.InstanceStatus != "healthy" || r.State == nil || f.statsCalls != before || r.Resources != nil || r.CoreVersionError != "" {
		t.Fatalf("unexpected health observation: %+v, stats calls %d -> %d", r, before, f.statsCalls)
	}
	f.container.Config.Labels = nil
	if r := m.ObserveHealth(context.Background()); r.ContainerStatus != "conflict" || r.InstanceStatus == "healthy" {
		t.Fatalf("unowned container supplied the ring status: %+v", r)
	}
}
func TestInterruptedPullResumesSamePlan(t *testing.T) {
	m, f := fixture(t)
	f.pullErr = errors.New("network down")
	if _, e := m.Run(context.Background(), nil); e == nil {
		t.Fatal("error hidden")
	}
	before, e := LoadState(m.StatePath)
	if e != nil || before.Phase != "planned" || len(f.volumes) != 0 {
		t.Fatal(before, e)
	}
	f.pullErr = nil
	run(t, m)
	after, _ := LoadState(m.StatePath)
	if f.resolveCalls != 1 || after.ID != before.ID || after.PinnedImage != before.PinnedImage {
		t.Fatal("plan changed on retry")
	}
}
func TestForeignResourcesAndMissingPlatformDoNotCreateVolumes(t *testing.T) {
	for _, scenario := range []string{"foreign-volume", "foreign-container", "missing-platform", "inspect-failure"} {
		t.Run(scenario, func(t *testing.T) {
			m, f := fixture(t)
			switch scenario {
			case "foreign-volume":
				f.volumes[HTMLVolume] = docker.Volume{Name: HTMLVolume}
			case "foreign-container":
				f.container = &docker.Container{ID: "foreign"}
			case "missing-platform":
				f.arch = "arm64"
			case "inspect-failure":
				f.inspectErr = errors.New("access denied")
			}
			if _, e := m.Run(context.Background(), nil); e == nil {
				t.Fatal("unsafe install accepted")
			}
			if f.creates != 0 || f.pulls != 0 || f.starts != 0 {
				t.Fatal(f)
			}
		})
	}
}
func TestMissingStorageAndContainerAreNeverRecreatedAfterDeployment(t *testing.T) {
	for _, scenario := range []string{"volume", "container", "changed-volume", "changed-image", "bad-bind"} {
		t.Run(scenario, func(t *testing.T) {
			m, f := fixture(t)
			run(t, m)
			initial := f.starts
			switch scenario {
			case "volume":
				delete(f.volumes, SQLVolume)
			case "container":
				f.container = nil
			case "changed-volume":
				v := f.volumes[SQLVolume]
				v.Options = map[string]string{"device": "/foreign"}
				f.volumes[SQLVolume] = v
			case "changed-image":
				f.container.Image = "sha256:" + strings.Repeat("d", 64)
			case "bad-bind":
				f.container.HostConfig.Binds = nil
			}
			if _, e := m.Run(context.Background(), nil); e == nil {
				t.Fatal("unsafe resume accepted")
			}
			if f.creates != 1 || f.starts != initial {
				t.Fatal("mutated deployment")
			}
		})
	}
}
func TestHealthFailureAndConfigurationChangesPreserveResources(t *testing.T) {
	m, f := fixture(t)
	f.unhealthy = true
	if _, e := m.Run(context.Background(), nil); e == nil {
		t.Fatal("unhealthy accepted")
	}
	if len(f.volumes) != 2 || f.container == nil {
		t.Fatal("data removed")
	}
	f.container.State.Health.Status = "healthy"
	run(t, m)
	changed := DefaultSettings()
	changed.Image = "ghcr.io/jeedom/core:99.0.0"
	if _, e := m.Run(context.Background(), &changed); e == nil {
		t.Fatal("implicit update accepted")
	}
	f.container.State.Running = false
	state, _ := LoadState(m.StatePath)
	state.Desired = "stopped"
	state.Mode = "manual"
	if e := SaveState(m.StatePath, state); e != nil {
		t.Fatal(e)
	}
	before := f.starts
	run(t, m)
	if f.starts != before {
		t.Fatal("desired stop ignored")
	}
}
func TestCorruptStateAndOperationLockBlockInstall(t *testing.T) {
	m, f := fixture(t)
	l, e := lock.Acquire(m.Tasks.LockPath)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = m.Run(context.Background(), nil); !errors.Is(e, lock.ErrBusy) {
		t.Fatal(e)
	}
	l.Close()
	if e = atomicfile.Write(m.StatePath, []byte("{broken"), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e = m.Run(context.Background(), nil); e == nil {
		t.Fatal("corrupt state ignored")
	}
	if f.resolveCalls != 0 {
		t.Fatal(f)
	}
	if m.Observe(context.Background()).Enabled {
		t.Fatal("corrupt state enabled")
	}
	b, _ := os.ReadFile(m.StatePath)
	if string(b) != "{broken" {
		t.Fatal("state overwritten")
	}
}
func TestSettingsAndRegistryCredentials(t *testing.T) {
	s := DefaultSettings()
	if e := s.Validate(); e != nil {
		t.Fatal(e)
	}
	for _, ref := range []string{"latest", "https://ghcr.io/jeedom/core:4.6.2", "ghcr.io/jeedom/core", "ghcr.io/a:tag?secret", "x/y:tag\n"} {
		s.Image = ref
		if s.Validate() == nil {
			t.Fatal(ref)
		}
	}
	p := filepath.Join(t.TempDir(), "auth")
	if e := os.WriteFile(p, []byte(`{"username":"user","password":"secret","serveraddress":"ghcr.io"}`), 0644); e != nil {
		t.Fatal(e)
	}
	if _, e := RegistryAuth(p); e == nil {
		t.Fatal("public credentials accepted")
	}
	os.Chmod(p, 0600)
	if value, e := RegistryAuth(p); e != nil || value == "" {
		t.Fatal(e)
	}
}

func TestFreshInstallResolvesVersionEvenWhenAnImageIsCached(t *testing.T) {
	m, engine := fixture(t)
	engine.pulled = true
	run(t, m)
	if engine.resolveCalls != 1 || stateOf(t, m).PinnedImage == "" {
		t.Fatal("fresh installation skipped version resolution")
	}
}

func TestInstallImageProgressVisibleAcrossProcessesOnlyForMissingImage(t *testing.T) {
	for _, cached := range []bool{false, true} {
		m, f := fixture(t)
		f.pulled = cached
		reader := &tasks.Manager{Dir: m.Tasks.Dir, LockPath: m.Tasks.LockPath}
		var seen []int
		m.Tasks.OnStep = func(_ string) {
			if status := reader.InstallImageStatus(); status.Pulling {
				seen = append(seen, status.Percent)
			}
		}
		run(t, m)
		if cached && len(seen) != 0 || !cached && (len(seen) != 2 || seen[0] != 0 || seen[1] != 25) {
			t.Fatalf("cached=%v: %v", cached, seen)
		}
		if reader.InstallImageStatus().Pulling {
			t.Fatal("finished task retained")
		}
	}
}

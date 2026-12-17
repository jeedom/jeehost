package deploy

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeedom/jeehost/internal/docker"
)

func measuredVolume(name, id, role string, bytes int64) docker.DiskVolume {
	return docker.DiskVolume{Name: name, Labels: labels(id, role), UsageData: &struct{ Size int64 }{Size: bytes}}
}

func TestDiskResourcesCountOnlyOwnedVolumesAndKeepUnavailableDistinctFromZero(t *testing.T) {
	m, f, now := supervised(t)
	id := stateOf(t, m).ID
	html := measuredVolume(HTMLVolume, id, "html", 30)
	sql := measuredVolume(SQLVolume, id, "mysql", 70)
	e := &diskEngine{fakeEngine: f, usage: docker.DiskUsage{Volumes: []docker.DiskVolume{html, sql, measuredVolume("jeehost-mosquitto-data", "broker", "mosquitto-data", 500)}}}
	m.Engine = func() (Engine, error) { return e, nil }
	if r := m.Observe(context.Background()); r.Disk != nil {
		t.Fatal("unsampled disk reported", r.Disk)
	}
	m.sampleDisk(context.Background())
	r := m.Observe(context.Background())
	if r.Disk == nil || r.Disk.Bytes != 100 || !r.Disk.SampledAt.Equal(*now) {
		t.Fatal(r.Disk)
	}
	f.container.State.Running = false
	f.container.State.Status = "exited"
	if r = m.Observe(context.Background()); r.Disk == nil || r.Disk.Bytes != 100 {
		t.Fatal("stopped instance lost disk data", r)
	}
	for _, scenario := range []string{"zero", "missing", "unknown", "foreign", "wrong-role", "stale", "error"} {
		t.Run(scenario, func(t *testing.T) {
			e.usage.Volumes = []docker.DiskVolume{html, sql}
			e.negotiateErr = nil
			switch scenario {
			case "zero":
				e.usage.Volumes[0].UsageData = &struct{ Size int64 }{0}
				e.usage.Volumes[1].UsageData = &struct{ Size int64 }{0}
			case "missing":
				e.usage.Volumes = e.usage.Volumes[:1]
			case "unknown":
				e.usage.Volumes[0].UsageData = &struct{ Size int64 }{-1}
			case "foreign":
				e.usage.Volumes[0].Labels = labels("other", "html")
			case "wrong-role":
				e.usage.Volumes[0].Labels = labels(id, "mysql")
			case "error":
				e.negotiateErr = errors.New("Docker unavailable")
			}
			m.sampleDisk(context.Background())
			e.negotiateErr = nil
			if scenario == "stale" {
				*now = now.Add(3 * time.Minute)
			}
			disk := m.Observe(context.Background()).Disk
			if scenario == "zero" {
				if disk == nil || disk.Bytes != 0 {
					t.Fatal(disk)
				}
			} else if disk != nil {
				t.Fatal("invalid or incomplete size presented", disk)
			}
		})
	}
}

type waitingDiskEngine struct {
	Engine
	started chan struct{}
}

func (e *waitingDiskEngine) DiskUsage(ctx context.Context) (docker.DiskUsage, error) {
	close(e.started)
	<-ctx.Done()
	return docker.DiskUsage{}, ctx.Err()
}
func TestDiskSamplingDoesNotBlockObservationAndStopsWithService(t *testing.T) {
	m, f, _ := supervised(t)
	e := &waitingDiskEngine{Engine: f, started: make(chan struct{})}
	m.Engine = func() (Engine, error) { return e, nil }
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() { m.RunDiskSampling(ctx); close(done) }()
	select {
	case <-e.started:
	case <-time.After(time.Second):
		t.Fatal("sampler did not start")
	}
	if r := m.Observe(context.Background()); r.InstanceStatus != "healthy" || r.Disk != nil {
		t.Fatal(r)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("sampler did not stop")
	}
}

func TestDiskSamplingSlowsInBackgroundAndWakesWithoutRepeatingFreshScans(t *testing.T) {
	m, f, now := supervised(t)
	id := stateOf(t, m).ID
	e := &diskEngine{fakeEngine: f, usage: docker.DiskUsage{Volumes: []docker.DiskVolume{
		measuredVolume(HTMLVolume, id, "html", 30), measuredVolume(SQLVolume, id, "mysql", 70),
	}}}
	m.Engine = func() (Engine, error) { return e, nil }
	interval := 5 * time.Minute
	m.DiskSamplingInterval = func() time.Duration { return interval }
	if delay := m.diskSampleDelay(); delay != 0 {
		t.Fatal("first disk sample was deferred", delay)
	}
	m.sampleDisk(context.Background())
	*now = now.Add(3 * time.Minute)
	if delay := m.diskSampleDelay(); delay != 2*time.Minute {
		t.Fatal("idle scan cadence", delay)
	}
	if r := m.Observe(context.Background()); r.Disk == nil || r.Disk.Bytes != 100 {
		t.Fatal("idle sample expired before the next collection", r.Disk)
	}
	interval = time.Minute // A returning browser wakes the pending timer.
	if delay := m.diskSampleDelay(); delay != 0 {
		t.Fatal("returning viewer did not make an old sample due", delay)
	}
	if r := m.Observe(context.Background()); r.Disk == nil {
		t.Fatal("changing cadence discarded an otherwise valid sample")
	}
	m.sampleDisk(context.Background())
	if delay := m.diskSampleDelay(); delay != time.Minute {
		t.Fatal("browser wake could repeat a fresh scan", delay)
	}
	*now = now.Add(30 * time.Second)
	interval = 0
	if delay := m.diskSampleDelay(); delay != 30*time.Second {
		t.Fatal("invalid interval bypassed the minimum scan period", delay)
	}
	interval = 5 * time.Minute
	e.negotiateErr = errors.New("Docker unavailable")
	m.sampleDisk(context.Background())
	if r := m.Observe(context.Background()); r.Disk != nil {
		t.Fatal("failed sample reused an old size", r.Disk)
	}
	if delay := m.diskSampleDelay(); delay != 5*time.Minute {
		t.Fatal("failure caused an unbounded retry loop", delay)
	}
}

type signalingDiskEngine struct {
	Engine
	samples chan struct{}
}

func (e *signalingDiskEngine) DiskUsage(context.Context) (docker.DiskUsage, error) {
	e.samples <- struct{}{}
	return docker.DiskUsage{}, nil
}

func TestDiskWakeInterruptsIdleTimerAndCancellationStopsIt(t *testing.T) {
	m, f, _ := supervised(t)
	var elapsed atomic.Int64
	var active atomic.Bool
	start := time.Now()
	m.Now = func() time.Time { return start.Add(time.Duration(elapsed.Load())) }
	m.DiskSamplingInterval = func() time.Duration {
		if active.Load() {
			return time.Minute
		}
		return 5 * time.Minute
	}
	wake := make(chan struct{}, 1)
	m.DiskSamplingWake = wake
	e := &signalingDiskEngine{Engine: f, samples: make(chan struct{}, 4)}
	m.Engine = func() (Engine, error) { return e, nil }
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() { m.RunDiskSampling(ctx); close(done) }()
	waitSample := func() {
		t.Helper()
		select {
		case <-e.samples:
		case <-time.After(time.Second):
			t.Fatal("disk sampler did not run")
		}
	}
	waitSample()
	elapsed.Store(int64(3 * time.Minute))
	active.Store(true)
	wake <- struct{}{}
	waitSample()
	wake <- struct{}{}
	select {
	case <-e.samples:
		t.Fatal("repeated wake started another fresh scan")
	case <-time.After(25 * time.Millisecond):
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("disk timer kept the service running")
	}
}

func TestExternalVolumeResourcesCountOnlyMountedDockerVolumes(t *testing.T) {
	now := time.Now()
	m := &Manager{Now: func() time.Time { return now }, disk: &diskSampler{
		sampledAt: now,
		volumes: []docker.DiskVolume{
			measuredVolume("data", "", "", 100),
			measuredVolume("shared", "", "", 20),
			measuredVolume("unmounted", "", "", 1000),
		},
	}}
	mounts := []docker.Mount{
		{Type: "volume", Name: "data"}, {Type: "volume", Name: "shared"},
		{Type: "volume", Name: "data"}, {Type: "bind", Source: "/var/example"},
	}
	if disk := m.externalVolumeResources(mounts); disk == nil || disk.Bytes != 120 {
		t.Fatal(disk)
	}
	if disk := m.externalVolumeResources(append(mounts, docker.Mount{Type: "volume", Name: "missing"})); disk != nil {
		t.Fatal(disk)
	}
	now = now.Add(3 * time.Minute)
	if disk := m.externalVolumeResources(mounts); disk != nil {
		t.Fatal(disk)
	}
	if disk := m.externalVolumeResources(mounts[3:]); disk == nil || disk.Bytes != 0 {
		t.Fatal(disk)
	}
}

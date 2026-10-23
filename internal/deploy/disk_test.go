package deploy

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jeedom/jeego/internal/docker"
)

func measuredVolume(name, id, role string, bytes int64) docker.DiskVolume {
	return docker.DiskVolume{Name: name, Labels: labels(id, role), UsageData: &struct{ Size int64 }{Size: bytes}}
}

func TestDiskResourcesCountOnlyOwnedVolumesAndKeepUnavailableDistinctFromZero(t *testing.T) {
	m, f, now := supervised(t)
	id := stateOf(t, m).ID
	html := measuredVolume(HTMLVolume, id, "html", 30)
	sql := measuredVolume(SQLVolume, id, "mysql", 70)
	e := &diskEngine{fakeEngine: f, usage: docker.DiskUsage{Volumes: []docker.DiskVolume{html, sql, measuredVolume(MosquittoVolume, "broker", "mosquitto-data", 500)}}}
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

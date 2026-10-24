package app

import (
	"testing"
	"time"

	"github.com/jeedom/jeego/internal/deploy"
	"github.com/jeedom/jeego/internal/docker"
	"github.com/jeedom/jeego/internal/host"
)

func TestMetricFrameAggregatesServicesAndPreservesGaps(t *testing.T) {
	now := time.Now()
	cpu, ram := 20.0, uint64(100)
	resources := &docker.Resources{CPUPercent: &cpu, MemoryBytes: &ram, SampledAt: now}
	service := deploy.ServiceStatus{ID: "lns", Name: "LNS", Installed: true, Disk: &deploy.DiskResources{Bytes: 50, SampledAt: now}, Containers: []deploy.ServiceContainerStatus{{Status: "running", Resources: resources}, {Status: "running", Resources: resources}}}
	external := deploy.ExternalReport{Containers: []deploy.ExternalContainer{{Name: "db", ProjectID: "p1", Project: "Cloud", Status: "running", Resources: resources}, {Name: "web", ProjectID: "p1", Project: "Cloud", Status: "running", Resources: resources}}}
	frame := metricFrame(now, host.Info{}, deploy.Report{State: &deploy.State{}, Resources: resources}, []deploy.ServiceStatus{service}, external)
	if len(frame.Measurements) != 4 {
		t.Fatalf("per-container histories leaked: %+v", frame)
	}
	for _, m := range frame.Measurements {
		if m.ID == "service:lns" && (m.CPU == nil || *m.CPU != 40 || m.Memory == nil || *m.Memory != 200 || m.Disk == nil || *m.Disk != 50) {
			t.Fatal(m)
		}
		if m.ID == "compose:p1" && (m.CPU == nil || *m.CPU != 40 || m.Memory == nil || *m.Memory != 200 || m.Disk != nil) {
			t.Fatal(m)
		}
	}
	service.Containers[1].Resources = nil
	frame = metricFrame(now, host.Info{}, deploy.Report{}, []deploy.ServiceStatus{service}, deploy.ExternalReport{})
	v := frame.Measurements[1]
	if v.CPU != nil || v.Memory != nil || v.Disk == nil {
		t.Fatal("partial total must be unavailable", v)
	}
	service.ObservationBusy = true
	frame = metricFrame(now, host.Info{}, deploy.Report{}, []deploy.ServiceStatus{service}, deploy.ExternalReport{})
	v = frame.Measurements[1]
	if v.CPU != nil || v.Memory != nil || v.Disk != nil {
		t.Fatal("busy cache must not become a new sample", v)
	}
	resources.SampledAt = now.Add(-7 * time.Minute)
	if v := resourceValues(resources, "running", now); v.CPU != nil || v.Memory != nil {
		t.Fatal("stale measurement reused")
	}
	if v := resourceValues(nil, "exited", now); v.CPU == nil || *v.CPU != 0 || v.Memory == nil || *v.Memory != 0 {
		t.Fatal("known stopped containers consume zero", v)
	}
}

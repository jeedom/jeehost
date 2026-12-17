package app

import (
	"testing"
	"time"

	"github.com/jeedom/jeehost/internal/deploy"
	"github.com/jeedom/jeehost/internal/docker"
	"github.com/jeedom/jeehost/internal/host"
	"github.com/jeedom/jeehost/internal/network"
)

func TestMetricFrameAggregatesServicesAndPreservesGaps(t *testing.T) {
	now := time.Now()
	cpu, ram := 20.0, uint64(100)
	resources := &docker.Resources{CPUPercent: &cpu, MemoryBytes: &ram, SampledAt: now}
	service := deploy.ServiceStatus{ID: "lns", Name: "LNS", Installed: true, Disk: &deploy.DiskResources{Bytes: 50, SampledAt: now}, Containers: []deploy.ServiceContainerStatus{{Status: "running", Resources: resources}, {Status: "running", Resources: resources}}}
	external := deploy.ExternalReport{Containers: []deploy.ExternalContainer{{Name: "db", ProjectID: "p1", Project: "Cloud", Status: "running", Resources: resources}, {Name: "web", ProjectID: "p1", Project: "Cloud", Status: "running", Resources: resources}}}
	battery := 0
	h := host.Info{Resources: host.Resources{BatteryPercent: &battery, SampledAt: now}}
	frame := metricFrame(now, h, deploy.Report{State: &deploy.State{}, Resources: resources}, []deploy.ServiceStatus{service}, external, network.Report{})
	if len(frame.Measurements) != 4 {
		t.Fatalf("per-container histories leaked: %+v", frame)
	}
	for _, m := range frame.Measurements {
		if m.ID == "host" {
			if m.BatteryPercent == nil || *m.BatteryPercent != battery {
				t.Fatal("battery must be recorded for the host", m)
			}
		} else if m.BatteryPercent != nil {
			t.Fatal("battery must be absent from service metrics", m)
		}
		if m.ID == "service:lns" && (m.CPU == nil || *m.CPU != 40 || m.Memory == nil || *m.Memory != 200 || m.Disk == nil || *m.Disk != 50) {
			t.Fatal(m)
		}
		if m.ID == "compose:p1" && (m.CPU == nil || *m.CPU != 40 || m.Memory == nil || *m.Memory != 200 || m.Disk != nil) {
			t.Fatal(m)
		}
	}
	service.Containers[1].Resources = nil
	frame = metricFrame(now, host.Info{}, deploy.Report{}, []deploy.ServiceStatus{service}, deploy.ExternalReport{}, network.Report{})
	v := frame.Measurements[1]
	if v.CPU != nil || v.Memory != nil || v.Disk == nil {
		t.Fatal("partial total must be unavailable", v)
	}
	service.ObservationBusy = true
	frame = metricFrame(now, host.Info{}, deploy.Report{}, []deploy.ServiceStatus{service}, deploy.ExternalReport{}, network.Report{})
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

func TestMetricFrameNetworkFreshnessAndZero(t *testing.T) {
	now := time.Now()
	fresh := &network.Traffic{ReceiveBytesPerSecond: 0, TransmitBytesPerSecond: 125000, SampledAt: now}
	stale := &network.Traffic{ReceiveBytesPerSecond: 1000, SampledAt: now.Add(-7 * time.Minute)}
	future := &network.Traffic{SampledAt: now.Add(time.Second)}
	report := network.Report{Interfaces: []network.Interface{
		{Name: "eth0", Connected: true, Traffic: fresh},
		{Name: "wlan0", Connected: true, Traffic: stale},
		{Name: "eth1", Connected: true},
		{Name: "eth2", Connected: false, Traffic: fresh},
		{Name: "eth3", Connected: true, Traffic: future},
	}}
	frame := metricFrame(now, host.Info{}, deploy.Report{}, nil, deploy.ExternalReport{}, report)
	if len(frame.Network) != 5 {
		t.Fatal(frame.Network)
	}
	first := frame.Network[0]
	if first.Name != "eth0" || first.Receive == nil || *first.Receive != 0 || first.Transmit == nil || *first.Transmit != 125000 {
		t.Fatal(first)
	}
	for _, iface := range frame.Network[1:] {
		if iface.Receive != nil || iface.Transmit != nil {
			t.Fatal("unavailable traffic must remain a gap", iface)
		}
	}
	// Recorded values are independent of later observations.
	fresh.TransmitBytesPerSecond = 10
	if *first.Transmit != 125000 {
		t.Fatal("traffic values alias mutable reports")
	}
}

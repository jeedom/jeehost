package app

import (
	"time"

	"github.com/jeedom/jeego/internal/deploy"
	"github.com/jeedom/jeego/internal/docker"
	"github.com/jeedom/jeego/internal/host"
	"github.com/jeedom/jeego/internal/metrics"
	"github.com/jeedom/jeego/internal/network"
)

func freshMetric(at, now time.Time) bool {
	return !at.IsZero() && !at.After(now) && now.Sub(at) <= 6*time.Minute
}
func resourceValues(r *docker.Resources, status string, now time.Time) metrics.Values {
	if status == "exited" || status == "created" {
		cpu, memory := 0.0, uint64(0)
		return metrics.Values{CPU: &cpu, Memory: &memory}
	}
	if r == nil || !freshMetric(r.SampledAt, now) {
		return metrics.Values{}
	}
	return metrics.Values{CPU: r.CPUPercent, Memory: r.MemoryBytes}
}
func sumValues(values []metrics.Values) metrics.Values {
	if len(values) == 0 {
		return metrics.Values{}
	}
	cpu, memory := 0.0, uint64(0)
	result := metrics.Values{CPU: &cpu, Memory: &memory}
	for _, v := range values {
		if v.CPU == nil {
			result.CPU = nil
		} else {
			cpu += *v.CPU
		}
		if v.Memory == nil || ^uint64(0)-memory < *v.Memory {
			result.Memory = nil
		} else {
			memory += *v.Memory
		}
	}
	cpu = min(cpu, 100)
	return result
}
func diskValue(d *deploy.DiskResources, now time.Time) *uint64 {
	if d == nil || !freshMetric(d.SampledAt, now) {
		return nil
	}
	v := d.Bytes
	return &v
}

// Capture the raw observations, never the UI cache retained during a mutation.
// Shared volumes are already deduplicated by the deployment disk collector.
func metricFrame(now time.Time, h host.Info, j deploy.Report, services []deploy.ServiceStatus, external deploy.ExternalReport, net network.Report) metrics.Frame {
	frame := metrics.Frame{At: now.UTC()}
	add := func(id, name, kind string, v metrics.Values) {
		frame.Measurements = append(frame.Measurements, metrics.Measurement{Entity: metrics.Entity{ID: id, Name: name, Kind: kind}, Values: v})
	}
	hv := metrics.Values{}
	if freshMetric(h.Resources.SampledAt, now) {
		hv.CPU = h.Resources.CPUPercent
		hv.Memory = h.Resources.MemoryBytes
		hv.BatteryPercent = h.Resources.BatteryPercent
	}
	if h.TotalBytes > 0 {
		used := h.UsedBytes
		hv.Disk = &used
	}
	add("host", "Hôte", "host", hv)
	for _, iface := range net.Interfaces {
		v := metrics.TrafficValues{}
		if t := iface.Traffic; iface.Connected && t != nil && freshMetric(t.SampledAt, now) {
			rx, tx := t.ReceiveBytesPerSecond, t.TransmitBytesPerSecond
			v.Receive, v.Transmit = &rx, &tx
		}
		frame.Network = append(frame.Network, metrics.InterfaceMeasurement{Name: iface.Name, TrafficValues: v})
	}
	if j.State != nil {
		v := resourceValues(j.Resources, j.ContainerStatus, now)
		v.Disk = diskValue(j.Disk, now)
		add("jeedom", "Jeedom", "jeedom", v)
	}
	for _, s := range services {
		if !s.Installed || s.Removed {
			continue
		}
		v := metrics.Values{}
		if !s.ObservationBusy && s.Status != "busy" {
			if len(s.Containers) > 0 {
				members := make([]metrics.Values, 0, len(s.Containers))
				for _, c := range s.Containers {
					members = append(members, resourceValues(c.Resources, c.Status, now))
				}
				v = sumValues(members)
			} else {
				v = resourceValues(s.Resources, s.Status, now)
			}
			v.Disk = diskValue(s.Disk, now)
		}
		add("service:"+s.ID, s.Name, "service", v)
	}
	// Compose projects remain one service; no per-member series is persisted.
	groups := map[string][]metrics.Values{}
	names := map[string]string{}
	if !external.Busy && external.Error == "" {
		for _, c := range external.Containers {
			id, name := "external:"+c.Name, c.Name
			if c.ProjectID != "" {
				id, name = "compose:"+c.ProjectID, c.Project
			}
			groups[id] = append(groups[id], resourceValues(c.Resources, c.Status, now))
			names[id] = name
		}
	}
	for id, values := range groups {
		add(id, names[id], "service", sumValues(values))
	}
	return frame
}

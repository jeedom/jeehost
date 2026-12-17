package deploy

import (
	"context"
	"errors"
	"testing"

	"github.com/jeedom/jeehost/internal/docker"
)

func TestResourceFailureDoesNotDegradeHealthOrTriggerRecovery(t *testing.T) {
	m, f, now := supervised(t)
	f.statsErr = errors.New("stats temporarily unavailable")
	r := m.Observe(context.Background())
	if !r.Enabled || r.InstanceStatus != "healthy" || r.Error != "" || r.Resources != nil || r.ResourcesError == "" {
		t.Fatal(r)
	}
	confirm(t, m, now)
	if f.restarts != 0 || stateOf(t, m).Recovery.Attempts != 0 {
		t.Fatal("metrics failure caused recovery")
	}
}

func TestResourcesAreOnlyReadForTheRecognizedRunningContainer(t *testing.T) {
	for _, scenario := range []string{"running", "stopped", "paused", "restarting", "foreign"} {
		t.Run(scenario, func(t *testing.T) {
			m, f, _ := supervised(t)
			f.statsCalls = 0
			switch scenario {
			case "stopped":
				f.container.State.Running = false
				f.container.State.Status = "exited"
			case "paused":
				f.container.State.Paused = true
			case "restarting":
				f.container.State.Restarting = true
			case "foreign":
				f.container.Config.Labels = nil
			}
			r := m.Observe(context.Background())
			if scenario == "running" {
				if f.statsCalls != 1 || r.Resources == nil {
					t.Fatal(r)
				}
			} else if f.statsCalls != 0 || r.Resources != nil {
				t.Fatal("stats read for an unavailable or foreign container", scenario, r)
			}
		})
	}
}

func TestObserveReportsCalendarVersionFromJeedomContainer(t *testing.T) {
	m, f, _ := supervised(t)
	labels := f.container.Config.Labels
	const versionLabel = "org.opencontainers.image.version"
	for _, tc := range []struct{ label, want string }{
		{"", ""},
		{"4.6.2", ""},
		{"2026.13.1", ""},
		{"2026.11.2", "2026.11.2"},
	} {
		t.Run(tc.label, func(t *testing.T) {
			labels[versionLabel] = tc.label
			if r := m.Observe(context.Background()); r.ImageVersion != tc.want || !r.Enabled {
				t.Fatalf("image version = %q (want %q), enabled = %t", r.ImageVersion, tc.want, r.Enabled)
			}
		})
	}
	f.container.Config.Labels = map[string]string{versionLabel: "2026.11.3"}
	if r := m.Observe(context.Background()); r.ImageVersion != "" || r.ContainerStatus != "conflict" {
		t.Fatal(r)
	}
}

func TestServiceResourcesOnlyReadRecognizedRunningContainer(t *testing.T) {
	for _, scenario := range []string{"running", "stopped", "paused", "restarting", "foreign", "missing", "stats-error"} {
		t.Run(scenario, func(t *testing.T) {
			m, e, d := catalogFixture(t)
			d.Containers = d.Containers[:1]
			if err := runCatalog(m, d, "install", ServiceRequest{}); err != nil {
				t.Fatal(err)
			}
			e.statsCalls = 0
			c := e.members["jeehost-stack-db"]
			switch scenario {
			case "stopped":
				c.State.Running = false
				c.State.Status = "exited"
			case "paused":
				c.State.Paused = true
			case "restarting":
				c.State.Restarting = true
			case "foreign":
				c.Config.Labels = nil
			case "missing":
				c = docker.Container{}
			case "stats-error":
				e.statsErr = errors.New("metrics unavailable")
			}
			e.members["jeehost-stack-db"] = c
			r := m.ServiceStatus(context.Background(), d)
			if scenario == "running" {
				if r.Status != "running" || r.Resources == nil || e.statsCalls != 1 {
					t.Fatal(r, e.statsCalls)
				}
			} else if scenario == "stats-error" {
				if r.Status != "running" || r.Error != "" || r.Resources != nil || r.ResourcesError == "" {
					t.Fatal(r)
				}
			} else if r.Resources != nil || e.statsCalls != 0 {
				t.Fatal("stats for foreign or inactive container", r, e.statsCalls)
			}
		})
	}
}

func TestServiceDiskExcludesSharedJeedomConfiguration(t *testing.T) {
	m, e, d := catalogFixture(t)
	d.Containers = d.Containers[:1]
	if err := runCatalog(m, d, "install", ServiceRequest{}); err != nil {
		t.Fatal(err)
	}
	state, err := m.loadServiceState(d.ID)
	if err != nil {
		t.Fatal(err)
	}
	m.disk.volumes = []docker.DiskVolume{measuredVolume("jeehost-stack-data", state.ID, "stack-data", 15), measuredVolume(HTMLVolume, "foreign", "html", 1000)}
	m.disk.sampledAt = m.Now()
	r := m.ServiceStatus(context.Background(), d)
	if r.Disk == nil || r.Disk.Bytes != 15 {
		t.Fatal(r)
	}
	c := e.members["jeehost-stack-db"]
	c.Config.Labels = nil
	e.members["jeehost-stack-db"] = c
	if r = m.ServiceStatus(context.Background(), d); r.Disk != nil {
		t.Fatal("foreign container disk reported", r)
	}
}

package deploy

import (
	"context"
	"errors"
	"testing"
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

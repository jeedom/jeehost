package deploy

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeedom/jeego/internal/atomicfile"
	"github.com/jeedom/jeego/internal/docker"
	"github.com/jeedom/jeego/internal/tasks"
)

const testBootID = "11111111-1111-4111-8111-111111111111"

// These tests preserve the reboot contract for installations predating the
// machine API. API-enabled images are covered by api_boot_test.go.
func legacySupervised(t *testing.T) (*Manager, *fakeEngine, *time.Time) {
	t.Helper()
	m, f, now := supervised(t)
	if err := os.Remove(m.apiKeyPath()); err != nil {
		t.Fatal(err)
	}
	s := stateOf(t, m)
	f.container.Config.Env = []string{"TZ=" + s.Settings.Timezone}
	return m, f, now
}

func nextBoot(m *Manager, n int) string {
	id := fmt.Sprintf("22222222-2222-4222-8222-%012x", n)
	m.BootID = func() (string, error) { return id, nil }
	return id
}

func stoppedAfterBoot(f *fakeEngine) {
	f.container.State.Running = false
	f.container.State.Restarting = false
	f.container.State.Status = "exited"
	f.container.State.Health.Status = "unhealthy" // Docker can retain the old probe.
	f.container.State.ExitCode = 0
}

func TestRepeatedHostRebootsDoNotConsumeFailureBudget(t *testing.T) {
	m, f, now := legacySupervised(t)
	s := stateOf(t, m)
	s.Recovery.Attempts = 2
	s.Recovery.NextAttempt = now.Add(time.Hour)
	s.Recovery.GraceUntil = now.Add(time.Hour)
	if err := SaveState(m.StatePath, s); err != nil {
		t.Fatal(err)
	}
	for n := 1; n <= 5; n++ {
		stoppedAfterBoot(f)
		nextBoot(m, n)
		tick(t, m) // No failure confirmation, old grace, or failure backoff needed.
		s = stateOf(t, m)
		if f.starts != 1+n || !f.container.State.Running || s.Recovery.Attempts != 2 || s.Recovery.Suspended || s.Recovery.LastResult != "Jeedom sain après reboot de l'hôte" || len(f.volumes) != 2 || f.creates != 1 {
			t.Fatal("reboot charged or resources recreated", s.Recovery, f.starts)
		}
		*now = now.Add(time.Minute)
	}
	items, err := m.Tasks.List()
	if err != nil {
		t.Fatal(err)
	}
	boots := 0
	for _, task := range items {
		if task.Kind == "jeedom-boot" {
			boots++
			if task.Status != "succeeded" {
				t.Fatal(task)
			}
		}
		if task.Kind == "jeedom-recover" {
			t.Fatal("reboot reported as failure", task)
		}
	}
	if boots != 5 {
		t.Fatal("missing boot history", boots)
	}
}

func TestServiceRestartInSameHostBootDoesNotGrantFreeRecovery(t *testing.T) {
	m, f, now := legacySupervised(t)
	stoppedAfterBoot(f)
	// A new manager and recovered history simulate the manager process restarting.
	restarted := *m
	restarted.Tasks = tasks.New(filepath.Dir(m.Tasks.Dir), filepath.Dir(m.Tasks.LockPath))
	if err := restarted.Tasks.Recover(); err != nil {
		t.Fatal(err)
	}
	confirm(t, &restarted, now)
	if s := stateOf(t, m); s.Recovery.Attempts != 1 || f.starts != 2 {
		t.Fatal("service restart bypassed budget", s.Recovery)
	}
	items, _ := m.Tasks.List()
	for _, task := range items {
		if task.Kind == "jeedom-boot" {
			t.Fatal("service restart treated as reboot")
		}
	}
}

func TestFailedBootStartIsAttemptedOnceThenUsesNormalRecovery(t *testing.T) {
	m, f, now := legacySupervised(t)
	stoppedAfterBoot(f)
	nextBoot(m, 1)
	f.startErr = errors.New("start refused")
	tick(t, m)
	if f.starts != 2 || stateOf(t, m).Recovery.Attempts != 0 {
		t.Fatal("boot start charged")
	}
	for range 3 {
		restarted := *m
		tick(t, &restarted)
	}
	if f.starts != 2 {
		t.Fatal("repeated free boot starts")
	}
	*now = now.Add(11 * time.Minute)
	confirm(t, m, now)
	if s := stateOf(t, m); s.Recovery.Attempts != 1 || f.starts != 3 {
		t.Fatal("real failure bypassed budget", s.Recovery, f.starts)
	}
}

func TestRebootPreservesStoppedModesSuspensionAndPendingMaintenance(t *testing.T) {
	for _, scenario := range []string{"manual", "maintenance", "stopped", "pending-stop", "suspended", "image", "host"} {
		t.Run(scenario, func(t *testing.T) {
			m, f, now := legacySupervised(t)
			s := stateOf(t, m)
			switch scenario {
			case "manual", "maintenance":
				s.Mode = scenario
			case "stopped":
				s.Desired = "stopped"
			case "pending-stop":
				s.Desired = "stopped"
				s.PendingStop = true
			case "suspended":
				s.Recovery.Attempts = MaxAttempts
				s.Recovery.Suspended = true
			case "image":
				s.Mode = "maintenance"
				s.ImageChange = &ImageChange{Target: s.PinnedImage, ImageID: s.ImageID, Phase: "prepared", Mode: "auto", WasRunning: true}
			case "host":
				s.Mode = "maintenance"
				s.HostChange = &HostChange{Mode: "auto", WasRunning: true}
			}
			if err := SaveState(m.StatePath, s); err != nil {
				t.Fatal(err)
			}
			stoppedAfterBoot(f)
			nextBoot(m, 1)
			confirm(t, m, now)
			if f.starts != 1 || f.restarts != 0 || stateOf(t, m).Recovery.Attempts != s.Recovery.Attempts || stateOf(t, m).Recovery.Suspended != s.Recovery.Suspended {
				t.Fatal("saved intention bypassed", scenario)
			}
		})
	}
}

func TestBootWaitsForDockerAndDoesNotRestartAnAlreadyRunningContainer(t *testing.T) {
	m, f, _ := legacySupervised(t)
	stoppedAfterBoot(f)
	nextBoot(m, 1)
	f.negotiateErr = errors.New("Docker not ready")
	tick(t, m)
	tick(t, m)
	b, err := m.loadBoot()
	if err != nil || !b.Pending || f.starts != 1 || stateOf(t, m).Recovery.Failures != 0 {
		t.Fatal(b, err)
	}
	f.negotiateErr = nil
	tick(t, m)
	if f.starts != 2 {
		t.Fatal("boot request lost while Docker started")
	}
	// Docker itself already started this instance in the next host boot.
	nextBoot(m, 2)
	f.container.State.StartedAt = m.Now()
	f.container.State.Health.Status = "starting"
	tick(t, m)
	if f.starts != 2 || f.restarts != 0 || stateOf(t, m).Recovery.Attempts != 0 {
		t.Fatal("competed with Docker startup")
	}
	stoppedAfterBoot(f)
	tick(t, m)
	if f.starts != 2 {
		t.Fatal("delayed free start granted after observing running container")
	}
}

func TestBootRequestCannotStartForeignMissingOrSharedStorage(t *testing.T) {
	for _, scenario := range []string{"foreign", "missing", "shared", "port"} {
		t.Run(scenario, func(t *testing.T) {
			m, f, _ := legacySupervised(t)
			stoppedAfterBoot(f)
			nextBoot(m, 1)
			switch scenario {
			case "foreign":
				f.container.Config.Labels = nil
			case "missing":
				delete(f.volumes, SQLVolume)
			case "shared":
				f.others = []docker.Container{{ID: "other", Mounts: []docker.Mount{{Name: SQLVolume}}}}
			case "port":
				m.CheckPort = func() error { return errors.New("port occupied") }
			}
			err := m.Tick(context.Background())
			m.Tasks.Wait()
			if scenario == "foreign" && err == nil {
				t.Fatal("foreign container accepted")
			}
			if f.starts != 1 || f.restarts != 0 || f.creates != 1 {
				t.Fatal("unsafe boot request")
			}
		})
	}
}

func TestFirstUpgradeObservationEstablishesBaselineWithoutGrantingFreeStart(t *testing.T) {
	m, f, now := legacySupervised(t)
	if err := os.Remove(m.bootPath()); err != nil {
		t.Fatal(err)
	}
	stoppedAfterBoot(f)
	confirm(t, m, now)
	if s := stateOf(t, m); s.Recovery.Attempts != 1 || f.starts != 2 {
		t.Fatal("unknown previous boot granted a free recovery", s.Recovery)
	}
	// A corrupt marker is preserved and cannot authorize a start.
	if err := atomicfile.Write(m.bootPath(), []byte(`{"broken":true}`), 0600); err != nil {
		t.Fatal(err)
	}
	nextBoot(m, 1)
	stoppedAfterBoot(f)
	if err := m.Tick(context.Background()); err == nil {
		t.Fatal("invalid boot marker ignored")
	}
	b, _ := os.ReadFile(m.bootPath())
	if string(b) != `{"broken":true}` || f.starts != 2 {
		t.Fatal("corrupt marker overwritten")
	}
}

func TestBootDetectionFailureRetainsBoundedOrdinaryRecovery(t *testing.T) {
	m, f, now := legacySupervised(t)
	m.BootID = func() (string, error) { return "", errors.New("/proc unavailable") }
	stoppedAfterBoot(f)
	confirm(t, m, now)
	if s := stateOf(t, m); s.Recovery.Attempts != 1 || f.starts != 2 {
		t.Fatal(s.Recovery)
	}
}

func TestInterruptedBootTaskDoesNotGrantAnotherFreeStart(t *testing.T) {
	m, f, now := legacySupervised(t)
	stoppedAfterBoot(f)
	nextBoot(m, 1)
	ctx, cancel := context.WithCancel(context.Background())
	f.startAfter = cancel
	f.unhealthy = true
	if err := m.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	m.Tasks.Wait()
	cancel()
	if f.starts != 2 {
		t.Fatal("boot start not attempted")
	}
	if err := m.Tasks.Recover(); err != nil {
		t.Fatal(err)
	}
	f.startAfter = nil
	f.unhealthy = false
	restarted := *m
	confirm(t, &restarted, now)
	if f.starts != 2 || f.restarts != 0 || stateOf(t, m).Recovery.Attempts != 0 {
		t.Fatal("interrupted boot task bypassed grace")
	}
	*now = now.Add(11 * time.Minute)
	confirm(t, &restarted, now)
	if f.restarts != 1 || stateOf(t, m).Recovery.Attempts != 1 {
		t.Fatal("real unhealthy state not recovered")
	}
}

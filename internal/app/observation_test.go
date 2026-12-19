package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jeedom/jeehost/internal/atomicfile"
	"github.com/jeedom/jeehost/internal/deploy"
	"github.com/jeedom/jeehost/internal/luna"
	"github.com/jeedom/jeehost/internal/provision"
	"github.com/jeedom/jeehost/internal/tasks"
)

func TestLunaRingFollowsJeedom(t *testing.T) {
	auto := &deploy.State{Desired: "running"}
	suspended := &deploy.State{Desired: "running", Recovery: deploy.Recovery{Suspended: true}}
	for _, tc := range []struct {
		status string
		state  *deploy.State
		want   luna.RingState
	}{
		{"absent", nil, luna.JeehostStarting},
		{"absent", &deploy.State{Phase: "planned"}, luna.JeehostStarting},
		{"absent", &deploy.State{Phase: "planned", ImageID: "cached-image"}, luna.BlinkGreen},
		{"starting", auto, luna.BlinkGreen},
		{"healthy", auto, luna.SolidGreen},
		{"degraded", auto, luna.BlinkGreen},
		{"stopped", auto, luna.BlinkGreen},
		{"error", auto, luna.BlinkGreen},
		{"degraded", suspended, luna.SolidRed},
		{"healthy", suspended, luna.SolidGreen},
		{"stopped", &deploy.State{Desired: "stopped"}, luna.RingOff},
	} {
		if got := lunaRingState(deploy.Report{State: tc.state, InstanceStatus: tc.status}); got != tc.want {
			t.Errorf("%s, %+v: got %v, want %v", tc.status, tc.state, got, tc.want)
		}
	}
}

func TestIdleObservationContinuesWhileSafetyKeepsItsCadence(t *testing.T) {
	var schedule observationSchedule
	start := time.Date(2026, 10, 23, 12, 0, 0, 0, time.UTC)
	metrics, networks := 0, 0
	for tick := 0; tick <= 240; tick++ {
		plan := schedule.next(start.Add(time.Duration(tick)*15*time.Second), false, true)
		if !plan.supervision || !plan.networkRecovery {
			t.Fatal("idle telemetry delayed safety work", tick, plan)
		}
		if plan.metrics {
			metrics++
		}
		if plan.network {
			networks++
		}
		if plan.metrics != (tick%20 == 0) || plan.network != plan.metrics {
			t.Fatal("idle samples are not regular five-minute intervals", tick, plan)
		}
	}
	if metrics != 13 || networks != 13 {
		t.Fatal("background collection stopped", metrics, networks)
	}
}

func TestReturningViewerWakesTelemetryWithoutExtraSafetyWork(t *testing.T) {
	var schedule observationSchedule
	start := time.Now()
	schedule.next(start, false, true)
	plan := schedule.next(start.Add(14*time.Second), true, false)
	if !plan.metrics || !plan.network || plan.supervision || plan.networkRecovery {
		t.Fatal("return did not refresh immediately or repeated safety work", plan)
	}
	if plan = schedule.next(start.Add(15*time.Second), true, true); !plan.metrics || plan.network || !plan.supervision || !plan.networkRecovery {
		t.Fatal("live tick changed safety deadlines or missed telemetry", plan)
	}
	if plan = schedule.next(start.Add(29*time.Second), true, true); !plan.metrics || !plan.network {
		t.Fatal("live cadence was not restored", plan)
	}
	if plan = schedule.next(start.Add(44*time.Second), false, true); plan.metrics || plan.network {
		t.Fatal("closed page kept live sampling", plan)
	}
	if plan = schedule.next(start.Add(328*time.Second), false, true); plan.metrics || plan.network {
		t.Fatal("idle collection ran before five minutes elapsed", plan)
	}
	if plan = schedule.next(start.Add(329*time.Second), false, true); !plan.metrics || !plan.network {
		t.Fatal("idle collection did not continue", plan)
	}
}

func TestViewersShareAnExpiringLeaseAndBoundedWakeups(t *testing.T) {
	v := newViewers()
	now := time.Now()
	v.now = func() time.Time { return now }
	if v.active() || v.diskInterval() != 5*time.Minute {
		t.Fatal("service startup invented a viewer")
	}
	v.visit()
	if !v.active() || v.diskInterval() != time.Minute || len(v.wake) != 1 || len(v.wakeDisk) != 1 {
		t.Fatal("viewer did not wake both samplers")
	}
	<-v.wake
	<-v.wakeDisk
	now = now.Add(20 * time.Second)
	v.visit() // A second tab keeps the shared lease alive without another wake.
	if len(v.wake) != 0 || len(v.wakeDisk) != 0 {
		t.Fatal("ongoing polling repeatedly woke samplers")
	}
	now = now.Add(29 * time.Second)
	if !v.active() {
		t.Fatal("another viewer's lease was lost")
	}
	now = now.Add(time.Second)
	if v.active() {
		t.Fatal("closed or hidden page never expired")
	}
	v.visit()
	if len(v.wake) != 1 || len(v.wakeDisk) != 1 {
		t.Fatal("returning viewer did not wake both samplers")
	}
	var wg sync.WaitGroup
	for range 32 {
		wg.Go(func() {
			for range 100 {
				v.visit()
				v.active()
				v.diskInterval()
			}
		})
	}
	wg.Wait()
	if len(v.wake) != 1 || len(v.wakeDisk) != 1 {
		t.Fatal("concurrent viewers lost or multiplied wakeups")
	}
}

func TestLunaCableAndRegistryDuringInstall(t *testing.T) {
	var wait lunaDownloadWait
	pull := tasks.ImageInstallStatus{TaskID: "first", Percent: 24, Pulling: true}
	check := func(base luna.RingState, offline bool, status tasks.ImageInstallStatus, want luna.RingState) {
		t.Helper()
		if got := wait.display(base, offline, status); got != want {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
	check(luna.JeehostStarting, false, pull, 0)
	check(luna.JeehostStarting, true, pull, luna.NetworkOffline)
	check(luna.JeehostStarting, false, pull, luna.NetworkOffline)
	old := tasks.ImageInstallStatus{FailedTaskID: "first", RegistryUnavailable: true}
	check(luna.JeehostStarting, false, old, luna.NetworkOffline)
	check(luna.JeehostStarting, true, old, luna.NetworkOffline)
	check(luna.JeehostStarting, false, old, luna.NetworkOffline)
	pull.TaskID = "retry"
	pull.Percent = 0
	pull.RegistryUnavailable = true
	pull.FailedTaskID = "first"
	check(luna.JeehostStarting, false, pull, luna.NetworkOffline)
	check(luna.JeehostStarting, false, tasks.ImageInstallStatus{FailedTaskID: "retry", RegistryUnavailable: true}, luna.RegistryUnavailable)
	pull.TaskID = "third"
	pull.FailedTaskID = "retry"
	check(luna.JeehostStarting, false, pull, luna.RegistryUnavailable)
	pull.Percent = 1
	pull.RegistryUnavailable = false
	check(luna.JeehostStarting, false, pull, 0)
	check(luna.JeehostStarting, true, pull, luna.NetworkOffline)
	pull.Percent++
	check(luna.JeehostStarting, false, pull, 0)
	check(luna.JeehostStarting, false, tasks.ImageInstallStatus{FailedTaskID: "third", RegistryUnavailable: true}, luna.RegistryUnavailable)
	check(luna.SolidGreen, true, pull, luna.NetworkOffline)
	check(luna.SolidGreen, false, pull, luna.SolidGreen)
	check(luna.SolidRed, false, pull, luna.SolidRed)
}

func TestMonitorUpdates(t *testing.T) {
	root := t.TempDir()
	old := time.Now().AddDate(0, -4, 0)
	for _, name := range []string{"usr/sbin/needrestart", "var/lib/apt/periodic/update-stamp", "var/lib/apt/periodic/upgrade-stamp"} {
		path := filepath.Join(root, name)
		if err := atomicfile.Write(path, nil, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, old, old); err != nil {
			t.Fatal(err)
		}
	}
	m := provision.Maintainer{Root: root, Run: func(_ context.Context, name string, args ...string) ([]byte, error) {
		switch name {
		case "apt-config":
			return []byte("Upgrade='1'\nLists='1'"), nil
		case "/usr/sbin/needrestart":
			return []byte("NEEDRESTART-SVC: demo.service\n"), nil
		}
		t.Fatal(name, args)
		return nil, nil
	}}
	for frequency, delay := range map[string]string{"daily": "3 jours", "weekly": "3 semaines", "monthly": "3 mois"} {
		if err := atomicfile.WriteJSON(filepath.Join(root, "usr/share/jeehost-image/image.json"), map[string]string{"unattended_frequency": frequency}); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		var warned bool
		monitorUpdates(ctx, m, func(alerts []string, restart bool, _ provision.UnattendedStatus) {
			if restart {
				warned = len(alerts) == 2 && strings.HasSuffix(alerts[0], "3 jours.") && strings.HasSuffix(alerts[1], delay+".")
				cancel()
			}
		})
		cancel()
		if !warned {
			t.Fatal(frequency, "expected independent repository, upgrade and restart warnings")
		}
	}
}

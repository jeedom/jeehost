package deploy

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/jeedom/jeehost/internal/docker"
	"github.com/jeedom/jeehost/internal/lock"
)

func supervised(t *testing.T) (*Manager, *fakeEngine, *time.Time) {
	t.Helper()
	m, f := fixture(t)
	run(t, m)
	now := time.Date(2026, 10, 22, 12, 0, 0, 0, time.UTC)
	m.Now = func() time.Time { return now }
	s, err := LoadState(m.StatePath)
	if err != nil {
		t.Fatal(err)
	}
	s.Recovery = Recovery{}
	if err = SaveState(m.StatePath, s); err != nil {
		t.Fatal(err)
	}
	f.container.State.StartedAt = now.Add(-time.Hour)
	return m, f, &now
}
func tick(t *testing.T, m *Manager) {
	t.Helper()
	if err := m.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	m.Tasks.Wait()
}
func action(t *testing.T, m *Manager, name, mode string) {
	t.Helper()
	if _, err := m.Action(context.Background(), name, mode); err != nil {
		t.Fatal(err)
	}
}
func stateOf(t *testing.T, m *Manager) State {
	t.Helper()
	s, err := LoadState(m.StatePath)
	if err != nil {
		t.Fatal(err)
	}
	return s
}
func confirm(t *testing.T, m *Manager, now *time.Time) {
	t.Helper()
	for i := 0; i < ConfirmationSamples; i++ {
		tick(t, m)
		*now = now.Add(10 * time.Second)
	}
}

func TestVoluntaryStopSurvivesServiceRestartInAuto(t *testing.T) {
	m, f, now := supervised(t)
	action(t, m, "stop", "")
	if s := stateOf(t, m); s.Desired != "stopped" || s.Mode != "auto" || s.PendingStop {
		t.Fatal(s)
	}
	if f.container.HostConfig.RestartPolicy.Name != "no" || f.stops != 1 {
		t.Fatal(f)
	}
	restarted := *m
	confirm(t, &restarted, now)
	if f.starts != 1 || f.restarts != 0 {
		t.Fatal("voluntary stop undone")
	}
	action(t, &restarted, "start", "")
	if s := stateOf(t, m); s.Desired != "running" || f.starts != 2 || f.container.HostConfig.RestartPolicy.Name != "on-failure" {
		t.Fatal(s)
	}
}

func TestManualMaintenanceAndResumePreserveIntent(t *testing.T) {
	for _, mode := range []string{"manual", "maintenance"} {
		t.Run(mode, func(t *testing.T) {
			m, f, now := supervised(t)
			action(t, m, "mode", mode)
			f.container.State.Running = false
			f.container.State.Status = "exited"
			confirm(t, m, now)
			if f.starts != 1 || f.restarts != 0 || f.container.HostConfig.RestartPolicy.Name != "no" {
				t.Fatal("mode ignored")
			}
			if mode == "maintenance" {
				if stateOf(t, m).PreviousMode != "auto" {
					t.Fatal("previous mode lost")
				}
				action(t, m, "mode", "resume")
				confirm(t, m, now)
				if f.starts != 2 {
					t.Fatal("auto not restored")
				}
			}
		})
	}
	m, _, _ := supervised(t)
	action(t, m, "mode", "manual")
	action(t, m, "mode", "maintenance")
	action(t, m, "mode", "maintenance")
	action(t, m, "mode", "resume")
	if s := stateOf(t, m); s.Mode != "manual" || s.PreviousMode != "" {
		t.Fatal(s)
	}
}

func TestConfirmedHealthFailureRecoversWithoutRecreatingData(t *testing.T) {
	m, f, now := supervised(t)
	f.container.State.Health.Status = "unhealthy"
	tick(t, m)
	if f.restarts != 0 {
		t.Fatal("single failure restarted")
	}
	*now = now.Add(10 * time.Second)
	tick(t, m)
	if f.restarts != 0 {
		t.Fatal("unconfirmed failure restarted")
	}
	*now = now.Add(10 * time.Second)
	tick(t, m)
	if f.restarts != 1 || f.creates != 1 || f.resolveCalls != 1 || len(f.volumes) != 2 {
		t.Fatal(f)
	}
	s := stateOf(t, m)
	if s.Recovery.Attempts != 1 || s.Recovery.LastResult != "Jeedom sain après récupération" {
		t.Fatal(s.Recovery)
	}
	*now = now.Add(StablePeriod)
	tick(t, m)
	if stateOf(t, m).Recovery.Attempts != 0 {
		t.Fatal("stable health did not rearm")
	}
}

func TestRecoveryBudgetAndSuspensionSurviveRestart(t *testing.T) {
	m, f, now := supervised(t)
	f.container.State.Health.Status = "unhealthy"
	f.restartErr = errors.New("restart failed")
	for attempt := 1; attempt <= MaxAttempts; attempt++ {
		confirm(t, m, now)
		if s := stateOf(t, m); s.Recovery.Attempts != attempt {
			t.Fatal(attempt, s.Recovery)
		}
		restarted := *m
		m = &restarted
		*now = now.Add(11 * time.Minute)
	}
	confirm(t, m, now)
	s := stateOf(t, m)
	if !s.Recovery.Suspended || f.restarts != MaxAttempts || f.container.HostConfig.RestartPolicy.Name != "no" {
		t.Fatal(s.Recovery, f.restarts)
	}
	*now = now.Add(time.Hour)
	confirm(t, m, now)
	if f.restarts != MaxAttempts {
		t.Fatal("suspended budget bypassed")
	}
	f.restartErr = nil
	action(t, m, "retry", "")
	s = stateOf(t, m)
	if s.Recovery.Suspended || s.Recovery.Attempts != 0 || f.restarts != MaxAttempts+1 || f.container.HostConfig.RestartPolicy.Name != "on-failure" {
		t.Fatal(s.Recovery)
	}
}

func TestSlowStartupTransientFailureAndEngineOutageDoNotLoop(t *testing.T) {
	m, f, now := supervised(t)
	f.container.State.StartedAt = *now
	f.container.State.Health.Status = "starting"
	confirm(t, m, now)
	*now = now.Add(5 * time.Minute)
	confirm(t, m, now)
	if f.restarts != 0 || stateOf(t, m).Recovery.Failures != 0 {
		t.Fatal("startup grace ignored")
	}
	*now = now.Add(10 * time.Minute)
	tick(t, m)
	f.container.State.Health.Status = "healthy"
	tick(t, m)
	f.container.State.Health.Status = "unhealthy"
	tick(t, m)
	if stateOf(t, m).Recovery.Failures != 1 {
		t.Fatal("isolated failure counted cumulatively")
	}
	f.negotiateErr = errors.New("daemon down")
	confirm(t, m, now)
	if stateOf(t, m).Recovery.Failures != 0 || f.restarts != 0 {
		t.Fatal("outage counted as health failure")
	}
	f.negotiateErr = nil
	f.container.State.Restarting = true
	confirm(t, m, now)
	if f.restarts != 0 {
		t.Fatal("competed with Docker restart")
	}
}

func TestGraceAndBackoffAreBothRespected(t *testing.T) {
	m, f, now := supervised(t)
	s := stateOf(t, m)
	s.Recovery.Attempts = 1
	s.Recovery.NextAttempt = now.Add(15 * time.Minute)
	s.Recovery.GraceUntil = now.Add(time.Minute)
	if err := SaveState(m.StatePath, s); err != nil {
		t.Fatal(err)
	}
	f.container.State.Health.Status = "unhealthy"
	confirm(t, m, now)
	*now = now.Add(2 * time.Minute)
	confirm(t, m, now)
	if f.restarts != 0 {
		t.Fatal("backoff bypassed")
	}
	*now = now.Add(15 * time.Minute)
	tick(t, m)
	if f.restarts != 1 || stateOf(t, m).Recovery.Attempts != 2 {
		t.Fatal("due recovery missing")
	}
}

func TestSupervisionAndExplicitControlRefuseForeignOrMissingStorage(t *testing.T) {
	for _, scenario := range []string{"missing", "foreign", "changed-container"} {
		t.Run(scenario, func(t *testing.T) {
			m, f, now := supervised(t)
			f.container.State.Health.Status = "unhealthy"
			switch scenario {
			case "missing":
				delete(f.volumes, SQLVolume)
			case "foreign":
				v := f.volumes[SQLVolume]
				v.Labels = nil
				f.volumes[SQLVolume] = v
			case "changed-container":
				f.container.Config.Labels = nil
			}
			if scenario == "changed-container" {
				if err := m.Tick(context.Background()); err == nil {
					t.Fatal("foreign container accepted")
				}
			} else {
				confirm(t, m, now)
			}
			if _, err := m.Action(context.Background(), "restart", ""); err == nil {
				t.Fatal("unsafe explicit restart")
			}
			if f.restarts != 0 || f.starts != 1 || f.creates != 1 {
				t.Fatal("unsafe mutation")
			}
		})
	}
}

func TestSharedLockAndCorruptStateBlockSupervisor(t *testing.T) {
	m, f, _ := supervised(t)
	f.container.State.Health.Status = "unhealthy"
	l, err := lock.Acquire(m.Tasks.LockPath)
	if err != nil {
		t.Fatal(err)
	}
	tick(t, m)
	if stateOf(t, m).Recovery.Failures != 0 {
		t.Fatal("state mutated during another operation")
	}
	l.Close()
	if err = os.WriteFile(m.StatePath, []byte("{broken"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = m.Tick(context.Background()); err == nil {
		t.Fatal("corruption hidden")
	}
	b, _ := os.ReadFile(m.StatePath)
	if string(b) != "{broken" || f.restarts != 0 {
		t.Fatal("corrupt state changed")
	}
}

func TestInterruptedStopAndModePolicyChangeAreReconciled(t *testing.T) {
	m, f, _ := supervised(t)
	s := stateOf(t, m)
	s.Mode = "manual"
	s.Desired = "stopped"
	s.PendingStop = true
	// Simulate 0.2 policy and a process death after persisting the new intent.
	f.container.HostConfig.RestartPolicy = docker.RestartPolicy{Name: "unless-stopped"}
	if err := SaveState(m.StatePath, s); err != nil {
		t.Fatal(err)
	}
	tick(t, m)
	if f.stops != 1 || f.container.HostConfig.RestartPolicy.Name != "no" || stateOf(t, m).PendingStop {
		t.Fatal("pending stop not completed")
	}
	m2, f2, _ := supervised(t)
	f2.policyErr = errors.New("policy update failed")
	if _, err := m2.Action(context.Background(), "mode", "manual"); err == nil {
		t.Fatal("failure hidden")
	}
	if stateOf(t, m2).Mode != "manual" {
		t.Fatal("intent lost")
	}
	f2.policyErr = nil
	tick(t, m2)
	if f2.container.HostConfig.RestartPolicy.Name != "no" {
		t.Fatal("policy transition not resumed")
	}
}

func TestFailedStopIsVisibleAndDoesNotRetryEveryTick(t *testing.T) {
	m, f, now := supervised(t)
	f.stopErr = errors.New("stop failed")
	if _, err := m.Action(context.Background(), "stop", ""); err == nil {
		t.Fatal("error hidden")
	}
	confirm(t, m, now)
	if f.stops != 1 || !stateOf(t, m).Recovery.Suspended || f.container.HostConfig.RestartPolicy.Name != "no" {
		t.Fatal("unbounded stop retries")
	}
	f.stopErr = nil
	action(t, m, "stop", "")
	if stateOf(t, m).PendingStop {
		t.Fatal("stop not cleared")
	}
}

func TestIntentIsDurableWhileDockerIsUnavailable(t *testing.T) {
	m, f, _ := supervised(t)
	f.negotiateErr = errors.New("engine down")
	if _, err := m.Action(context.Background(), "mode", "manual"); err == nil {
		t.Fatal("engine failure hidden")
	}
	if _, err := m.Action(context.Background(), "stop", ""); err == nil {
		t.Fatal("engine failure hidden")
	}
	s := stateOf(t, m)
	if s.Mode != "manual" || s.Desired != "stopped" || !s.PendingStop || s.Recovery.Suspended {
		t.Fatal(s)
	}
	f.negotiateErr = nil
	tick(t, m)
	if f.stops != 1 || f.starts != 1 || f.container.HostConfig.RestartPolicy.Name != "no" {
		t.Fatal("saved stop not reconciled")
	}
}

func TestInstanceReportDistinguishesHealthFromRunningContainer(t *testing.T) {
	m, f, now := supervised(t)
	for _, tc := range []struct{ status, health, want string }{{"running", "healthy", "healthy"}, {"running", "unhealthy", "degraded"}, {"running", "", "error"}, {"exited", "", "stopped"}, {"dead", "", "error"}} {
		f.container.State.Status = tc.status
		f.container.State.Health.Status = tc.health
		if r := m.Observe(context.Background()); r.InstanceStatus != tc.want {
			t.Fatal(tc, r)
		}
	}
	f.container.State.Status = "running"
	f.container.State.Health.Status = "unhealthy"
	f.container.State.StartedAt = *now
	if r := m.Observe(context.Background()); r.InstanceStatus != "starting" {
		t.Fatal(r)
	}
}

func TestExitedContainerAfterReplacementDoesNotWaitForStartupGrace(t *testing.T) {
	m, f, now := supervised(t)
	f.container.State.Running = false
	f.container.State.Status = "exited"
	f.container.State.Health.Status = "unhealthy"
	f.container.State.StartedAt = *now
	s := stateOf(t, m)
	s.Recovery = Recovery{GraceUntil: now.Add(30 * time.Minute), LastResult: "Image remplacée ; données et état souhaité conservés"}
	if err := SaveState(m.StatePath, s); err != nil {
		t.Fatal(err)
	}
	confirm(t, m, now)
	if f.starts != 2 || f.restarts != 0 || stateOf(t, m).Recovery.Attempts != 1 {
		t.Fatal("exited container left stopped during grace", f.starts, stateOf(t, m).Recovery)
	}
}

func TestSupervisionPreconditionFailureIsVisibleAndDeduplicated(t *testing.T) {
	m, f, _ := supervised(t)
	original := f.container.Config.Labels
	f.container.Config.Labels = nil
	var messages []string
	m.Diagnostic = func(reason string) { messages = append(messages, reason); _ = m.SupervisionError() }
	for n := 0; n < 3; n++ {
		if err := m.Tick(context.Background()); err == nil {
			t.Fatal("foreign container accepted")
		}
	}
	if len(messages) != 1 || m.Observe(context.Background()).SupervisionError == "" {
		t.Fatal("precondition error invisible or repeated", messages)
	}
	if f.restarts != 0 || f.starts != 1 {
		t.Fatal("unsafe recovery")
	}
	f.container.Config.Labels = original
	tick(t, m)
	if m.SupervisionError() != "" {
		t.Fatal("resolved error retained")
	}
}

func TestSupervisionPassiveBlocksExplainWhyWithoutConsumingRetries(t *testing.T) {
	for _, scenario := range []string{"paused", "no-health", "docker"} {
		t.Run(scenario, func(t *testing.T) {
			m, f, _ := supervised(t)
			switch scenario {
			case "paused":
				f.container.State.Paused = true
			case "no-health":
				f.container.State.Health.Status = ""
			case "docker":
				f.negotiateErr = errors.New("offline")
			}
			var messages []string
			m.Diagnostic = func(reason string) { messages = append(messages, reason) }
			for n := 0; n < 3; n++ {
				tick(t, m)
			}
			s := stateOf(t, m)
			if len(messages) != 1 || s.Recovery.Reason == "" || s.Recovery.Attempts != 0 || f.restarts != 0 {
				t.Fatal(messages, s.Recovery)
			}
		})
	}
}

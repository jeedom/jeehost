package network

import (
	"context"
	"strings"
	"testing"
	"time"
)

// Simule un saut d'horloge murale en réécrivant l'échéance persistée, comme le
// ferait une comparaison murale après un pas NTP.
func shiftPersistedDeadline(t *testing.T, m *Manager, deadline time.Time) {
	t.Helper()
	m.mu.Lock()
	defer m.mu.Unlock()
	p, err := m.load()
	if err != nil || p == nil {
		t.Fatal(p, err)
	}
	p.Deadline = deadline
	if err := m.save(p); err != nil {
		t.Fatal(err)
	}
}

func TestConfirmationIgnoresForwardWallClockStep(t *testing.T) {
	m, _ := fixture(t)
	m.Timeout = 3 * time.Second
	if _, err := m.Tasks.Start(context.Background(), "network-change", m.Work(staticRequest())); err != nil {
		t.Fatal(err)
	}
	p := waitPending(t, m)
	if !p.Deadline.After(p.AppliedAt) || p.Deadline.Sub(p.AppliedAt) != m.Timeout {
		t.Fatal("deadline must start after application", p.AppliedAt, p.Deadline)
	}
	// L'heure murale avance de plusieurs heures : l'échéance persistée semble
	// dépassée, mais le délai monotone de confirmation court toujours.
	shiftPersistedDeadline(t, m, time.Now().Add(-5*time.Hour))
	time.Sleep(600 * time.Millisecond)
	if current, err := m.PendingStatus(); err != nil || current == nil || current.Phase != "waiting" {
		t.Fatal("forward clock step triggered a rollback", current, err)
	}
	if err := m.Confirm(p.ID, "192.168.1.20", false); err != nil {
		t.Fatal("confirmation refused after a forward clock step", err)
	}
	m.Tasks.Wait()
	items, _ := m.Tasks.List()
	if items[0].Status != "succeeded" {
		t.Fatal(items)
	}
}

func TestRollbackIgnoresBackwardWallClockStep(t *testing.T) {
	m, f := fixture(t)
	m.Timeout = 400 * time.Millisecond
	if _, err := m.Tasks.Start(context.Background(), "network-change", m.Work(staticRequest())); err != nil {
		t.Fatal(err)
	}
	p := waitPending(t, m)
	// L'heure murale recule : l'échéance persistée paraît lointaine, mais le
	// retour arrière doit survenir à l'échéance monotone.
	shiftPersistedDeadline(t, m, time.Now().Add(5*time.Hour))
	done := make(chan struct{})
	go func() { m.Tasks.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("rollback delayed by a backward clock step")
	}
	if err := m.Confirm(p.ID, "192.168.1.20", false); err == nil {
		t.Fatal("expired change confirmed")
	}
	if current, err := m.PendingStatus(); err != nil || current != nil {
		t.Fatal(current, err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if !strings.Contains(strings.Join(f.calls, "\n"), "connection up uuid "+oldUUID) {
		t.Fatal("old profile not restored")
	}
}

func TestDeadlineFallsBackToPersistedValueAfterRestart(t *testing.T) {
	m, _ := fixture(t)
	now := time.Now()
	if m.deadlinePassed(pendingDeadlineKey("a"), now, now.Add(time.Minute)) {
		t.Fatal("persisted future deadline ignored")
	}
	if !m.deadlinePassed(pendingDeadlineKey("a"), now, now.Add(-time.Second)) {
		t.Fatal("persisted past deadline ignored")
	}
	persisted := m.armDeadline(pendingDeadlineKey("b"), now, time.Minute)
	if persisted.Location() != time.UTC || !persisted.Equal(now.Add(time.Minute)) {
		t.Fatal(persisted)
	}
	// Un nouvel identifiant remplace l'ancien sans accumuler d'échéances.
	m.armDeadline(pendingDeadlineKey("c"), now, time.Minute)
	m.armDeadline(setupDeadlineKey("s"), now, time.Minute)
	if len(m.deadlines) != 2 {
		t.Fatal(m.deadlines)
	}
	if !m.deadlinePassed(pendingDeadlineKey("b"), now, now.Add(-time.Second)) {
		t.Fatal("replaced deadline still used")
	}
}

func TestNetworkSetupVerificationUsesInMemoryDeadline(t *testing.T) {
	m, f := setupFixture(t, false)
	setupRun(t, m, true)
	setupStateAt(t, m, "awaiting-reboot")
	rebootSetup(t, m, f)
	f.healthy = false
	setupReconcile(t, m)
	s := setupStateAt(t, m, "verifying")
	// Un pas NTP après le boot rend l'échéance persistée déjà dépassée.
	s.Deadline = f.now.Add(-time.Hour)
	if err := m.saveSetup(s); err != nil {
		t.Fatal(err)
	}
	setupReconcile(t, m)
	setupStateAt(t, m, "verifying")
	f.now = f.now.Add(setupGrace + time.Second)
	setupReconcile(t, m)
	setupStateAt(t, m, "rolled-back")
}

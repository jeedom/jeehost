package cellular

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jeedom/jeehost/internal/lock"
)

func fallbackFixture(t *testing.T) (*Manager, *fixture) {
	t.Helper()
	m, f := setup(t)
	configure(t, m, f)
	f.primaryOnline = false
	for i := 0; i < 3; i++ {
		f.advance(20 * time.Second)
		tick(m)
	}
	s, err := m.load()
	if err != nil || !s.Fallback {
		t.Fatal("fallback setup failed", err)
	}
	f.calls = nil
	f.backupOnline = false
	return m, f
}

func countReconnects(f *fixture) (down, up int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, call := range f.calls {
		if strings.Contains(call, "connection down") {
			down++
		}
		if strings.Contains(call, "connection up") {
			up++
		}
	}
	return
}

func TestInternetRecoveryRequiresThreeFailuresAndVerifiesRestoration(t *testing.T) {
	m, f := fallbackFixture(t)
	original := m.Run
	m.Run = func(ctx context.Context, name string, args ...string) (string, error) {
		line := strings.Join(args, " ")
		if strings.Contains(line, "connection down") {
			s, _ := m.load()
			r, err := m.loadInternetRecovery(s.UUID)
			if err != nil || r.Attempts != 1 || !r.Pending {
				t.Error("attempt not persisted before disconnect", r, err)
			}
		}
		raw, err := original(ctx, name, args...)
		if strings.Contains(line, "connection up") && err == nil {
			f.mu.Lock()
			f.backupOnline = true
			f.mu.Unlock()
		}
		return raw, err
	}
	for i := 0; i < 2; i++ {
		f.advance(20 * time.Second)
		tick(m)
		if down, up := countReconnects(f); down != 0 || up != 0 {
			t.Fatal("transient Internet failure disconnected the modem")
		}
	}
	f.advance(20 * time.Second)
	tick(m)
	if down, up := countReconnects(f); down != 1 || up != 1 {
		t.Fatal("activated bearer was not reconnected", down, up)
	}
	s, _ := m.load()
	r, err := m.loadInternetRecovery(s.UUID)
	if err != nil || r.Attempts != 1 || r.Pending || m.Status().Phase != "fallback" {
		t.Fatal(r, err, m.Status())
	}
	for _, call := range f.calls {
		if strings.Contains(call, "connection down") && !strings.Contains(call, "uuid "+s.UUID) {
			t.Fatal("disconnected a foreign connection", call)
		}
	}
	// A successful restart alone does not replenish the budget.
	for i := 0; i < 9; i++ {
		f.advance(time.Minute)
		tick(m)
	}
	r, _ = m.loadInternetRecovery(s.UUID)
	if r.Attempts != 1 {
		t.Fatal("rearmed before sustained Internet")
	}
	f.advance(time.Minute)
	tick(m)
	r, _ = m.loadInternetRecovery(s.UUID)
	if r.Attempts != 0 {
		t.Fatal("stable Internet did not rearm reconnects", r)
	}
}

func TestInternetRecoveryLimitSurvivesRestartAndFailedActivation(t *testing.T) {
	for _, failUp := range []bool{false, true} {
		name := "active-without-internet"
		if failUp {
			name = "disconnected-after-failed-reconnect"
		}
		t.Run(name, func(t *testing.T) {
			m, f := fallbackFixture(t)
			f.failUp = failUp
			for i := 0; i < 60; i++ {
				f.advance(20 * time.Second)
				tick(m)
			}
			_, up := countReconnects(f)
			if up != internetRecoveryLimit {
				t.Fatal("unbounded or missing reconnects", up)
			}
			s, _ := m.load()
			r, err := m.loadInternetRecovery(s.UUID)
			if err != nil || r.Attempts != internetRecoveryLimit || !strings.Contains(m.Status().Reason, "trois reconnexions") {
				t.Fatal(r, err, m.Status())
			}
			// Staying suspended must not alternate diagnostics on every tick.
			diagnostics := 0
			m.Diagnostic = func(string, string) { diagnostics++ }
			for i := 0; i < 3; i++ {
				f.advance(20 * time.Second)
				tick(m)
			}
			if diagnostics != 0 {
				t.Fatal("suspended recovery repeated diagnostics", diagnostics)
			}
			info, err := os.Stat(m.internetRecoveryPath())
			if err != nil || info.Mode().Perm() != 0600 {
				t.Fatal("recovery file must remain private", err)
			}
			restarted := New(m.Tasks)
			restarted.Root, restarted.Run, restarted.Probe, restarted.Now = m.Root, m.Run, m.Probe, m.Now
			for i := 0; i < 10; i++ {
				f.advance(time.Minute)
				tick(restarted)
			}
			if _, after := countReconnects(f); after != up {
				t.Fatal("service restart replenished the attempt limit")
			}
			f.failUp = false
			configure(t, m, f)
			r, _ = m.loadInternetRecovery(s.UUID)
			if r.Attempts != 0 || r.Pending {
				t.Fatal("explicit configuration did not rearm recovery", r)
			}
		})
	}
}

func TestInternetRecoveryRespectsCooldownAndOperationLock(t *testing.T) {
	m, f := fallbackFixture(t)
	l, err := lock.Acquire(m.Tasks.LockPath)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		f.advance(20 * time.Second)
		tick(m)
	}
	if down, up := countReconnects(f); down != 0 || up != 0 {
		t.Fatal("reconnected while another operation owned the lock")
	}
	l.Close()
	tick(m)
	s, _ := m.load()
	r, _ := m.loadInternetRecovery(s.UUID)
	if r.Attempts != 1 {
		t.Fatal(r)
	}
	f.advance(time.Minute)
	tick(m)
	if _, up := countReconnects(f); up != 1 {
		t.Fatal("retried before cooldown")
	}
	f.advance(time.Minute)
	tick(m)
	if _, up := countReconnects(f); up != 2 {
		t.Fatal("did not retry after cooldown")
	}
}

func TestInternetRecoveryNeverUnlocksOrReusesPINForChangedSIM(t *testing.T) {
	for _, change := range []string{"locked", "different-sim", "locked-after-disconnect"} {
		t.Run(change, func(t *testing.T) {
			m, f := fallbackFixture(t)
			switch change {
			case "locked":
				f.unlock = "sim-pin"
			case "different-sim":
				f.simValue = "SIM-CHANGED"
			case "locked-after-disconnect":
				original := m.Run
				m.Run = func(ctx context.Context, name string, args ...string) (string, error) {
					raw, err := original(ctx, name, args...)
					if strings.Contains(strings.Join(args, " "), "connection down") {
						f.mu.Lock()
						f.unlock = "sim-pin"
						f.mu.Unlock()
					}
					return raw, err
				}
			}
			for i := 0; i < 20; i++ {
				f.advance(time.Minute)
				tick(m)
			}
			if _, up := countReconnects(f); up != 0 {
				t.Fatal("PIN could have been sent to a locked or changed SIM")
			}
		})
	}
}

func TestInternetRecoveryAlsoRepairsBearerBeforeFirstFailover(t *testing.T) {
	m, f := setup(t)
	configure(t, m, f)
	f.primaryOnline, f.backupOnline = false, false
	original := m.Run
	m.Run = func(ctx context.Context, name string, args ...string) (string, error) {
		raw, err := original(ctx, name, args...)
		if strings.Contains(strings.Join(args, " "), "connection down") {
			f.mu.Lock()
			f.backupOnline = true
			f.mu.Unlock()
		}
		return raw, err
	}
	for i := 0; i < 6; i++ {
		f.advance(20 * time.Second)
		tick(m)
	}
	s, err := m.load()
	if err != nil || !s.Fallback || m.Status().Phase != "fallback" {
		t.Fatal("failed to promote repaired modem", err, m.Status())
	}
}

func TestInternetRecoveryDoesNotTreatUnobservedTimeAsStability(t *testing.T) {
	m, f := setup(t)
	configure(t, m, f)
	s, _ := m.load()
	m.observeInternet(s.UUID, true)
	f.advance(11 * time.Minute)
	if _, stable := m.observeInternet(s.UUID, true); stable {
		t.Fatal("an observation gap replenished the recovery budget")
	}
	m.observeInternet(s.UUID, false)
	m.observeInternet(s.UUID, false)
	f.advance(2 * time.Minute)
	if failures, _ := m.observeInternet(s.UUID, false); failures != 1 {
		t.Fatal("nonconsecutive failures triggered recovery", failures)
	}
}

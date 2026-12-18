package update

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jeedom/jeehost/internal/atomicfile"
	"github.com/jeedom/jeehost/internal/lock"
	"github.com/jeedom/jeehost/internal/tasks"
)

const autoTestBoot = "aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa"

func automaticFixture(t *testing.T) (*WebController, *fakeLauncher, *time.Time, *int) {
	t.Helper()
	c, launcher := controller(t)
	now := time.Now().UTC()
	c.Automatic.Now = func() time.Time { return now }
	c.Automatic.notBefore = now.Add(automaticGrace)
	c.Automatic.BootID = func() (string, error) { return autoTestBoot, nil }
	calls := 0
	c.CheckVersion = func(context.Context, Channel) (Result, error) {
		calls++
		published := now.Add(-72 * time.Hour)
		return Result{Current: "0.1.1", Latest: "0.1.2", Available: true, PublishedAt: &published}, nil
	}
	return c, launcher, &now, &calls
}

func TestAutomaticBootWeeklyAndServiceRestart(t *testing.T) {
	c, l, now, calls := automaticFixture(t)
	a := c.Automatic
	ctx := context.Background()
	if err := a.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if *calls != 0 || !a.Status().NextCheckAt.Equal(now.Add(automaticGrace)) {
		t.Fatal("startup must wait five minutes", a.Status())
	}
	*now = now.Add(automaticGrace - time.Second)
	a.Tick(ctx)
	if *calls != 0 {
		t.Fatal("early network request")
	}
	*now = now.Add(time.Second)
	if err := a.Tick(ctx); err != nil || *calls != 1 || l.calls != 1 {
		t.Fatal("due update not launched", err, *calls, l.calls)
	}
	request, err := readRequest(c.ReceiptPath)
	if err != nil || !request.Automatic || request.Channel != Stable {
		t.Fatal("automatic policy lost before detached worker", request, err)
	}
	if err := runWorker(ctx, c.ReceiptPath, request.ID, request.Version, func(context.Context, Channel) error { return nil }); err != nil {
		t.Fatal(err)
	}
	l.busy = false
	due := now.Add(automaticInterval)
	// Recreate the controller, exactly as a Jeehost-only restart does.
	restarted := NewWebController(c.Tasks, "")
	restarted.Launcher, restarted.CheckVersion = l, c.CheckVersion
	restarted.Automatic.Now, restarted.Automatic.BootID = a.Now, a.BootID
	if err := restarted.Automatic.Tick(ctx); err != nil || *calls != 1 || !restarted.Automatic.Status().NextCheckAt.Equal(due) {
		t.Fatal("service restart reset the schedule", err, restarted.Automatic.Status())
	}
	*now = due
	if err := restarted.Automatic.Tick(ctx); err != nil || *calls != 2 {
		t.Fatal("weekly check missed", err, *calls)
	}
	items, err := c.Tasks.List()
	if err != nil || len(items) != 2 || items[0].Kind != "self-update-check" || items[0].Status != "succeeded" {
		t.Fatal("automatic controls missing from events", items, err)
	}
	// A new host boot advances the next control without another immediate check.
	restarted.Automatic.BootID = func() (string, error) { return "bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbb", nil }
	if err := restarted.Automatic.Tick(ctx); err != nil || !restarted.Automatic.Status().NextCheckAt.Equal(now.Add(automaticGrace)) || *calls != 2 {
		t.Fatal("host reboot not distinguished from service restart", err)
	}
}

func TestAutomaticDefersBusyOperationsWithoutConsumingSchedule(t *testing.T) {
	c, l, now, calls := automaticFixture(t)
	c.Automatic.Tick(context.Background())
	*now = now.Add(automaticGrace)
	op, err := lock.Acquire(c.Tasks.LockPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Automatic.Tick(context.Background()); !errors.Is(err, lock.ErrBusy) || *calls != 0 || c.Automatic.Status().LastCheckAt != nil {
		t.Fatal("busy operation consumed schedule", err)
	}
	op.Close()
	if err := c.Automatic.Tick(context.Background()); err != nil || *calls != 1 || l.calls != 1 {
		t.Fatal("deferred check not resumed", err)
	}
}

func TestAutomaticPolicyAndNetworkBackoff(t *testing.T) {
	for _, mode := range []string{"disabled", "beta", "young", "missing-date", "blocked", "network", "not-ready", "power", "network-pending"} {
		t.Run(mode, func(t *testing.T) {
			c, l, now, calls := automaticFixture(t)
			ctx := context.Background()
			c.Automatic.Tick(ctx)
			*now = now.Add(automaticGrace)
			stateDir, runtimeDir := c.Automatic.paths()
			switch mode {
			case "disabled":
				if err := c.SetAutomatic(false); err != nil {
					t.Fatal(err)
				}
			case "beta":
				if err := SaveChannel(stateDir, runtimeDir, Beta); err != nil {
					t.Fatal(err)
				}
			case "blocked":
				editAutomatic(stateDir, runtimeDir, func(s *automaticState) error { s.BlockedVersions = []string{"0.1.2"}; return nil })
			case "not-ready":
				c.Automatic.Ready = func() bool { return false }
			case "power":
				atomicfile.WriteJSON(filepath.Join(runtimeDir, "host-power-pending.json"), tasks.PowerRequest{Action: "reboot", ExpiresAt: time.Now().Add(time.Hour)})
			case "network-pending":
				atomicfile.WriteJSON(filepath.Join(stateDir, "network-pending.json"), struct{}{})
			case "young", "missing-date", "network":
				c.CheckVersion = func(context.Context, Channel) (Result, error) {
					*calls++
					if mode == "network" {
						return Result{}, errors.New("réseau indisponible")
					}
					r := Result{Current: "0.1.1", Latest: "0.1.2", Available: true}
					if mode == "young" {
						published := now.Add(-time.Hour)
						r.PublishedAt = &published
					}
					return r, nil
				}
			}
			err := c.Automatic.Tick(ctx)
			if l.calls != 0 {
				t.Fatal("unsafe automatic installation", mode)
			}
			if mode == "network" {
				s, readErr := readAutomatic(stateDir)
				if err == nil || readErr != nil || s.Message != "" || !strings.Contains(s.Error, "réseau") ||
					s.NextCheckAt == nil || !s.NextCheckAt.Equal(now.Add(time.Hour)) {
					t.Fatal("wrong persisted check failure", s, err, readErr)
				}
			} else if mode != "power" && mode != "network-pending" && err != nil {
				t.Fatal(err)
			}
			if slices.Contains([]string{"disabled", "beta", "not-ready", "power", "network-pending"}, mode) && *calls != 0 {
				t.Fatal("unexpected GitHub lookup", mode)
			}
		})
	}
}

func TestManualStableCheckClearsPreviousLookupError(t *testing.T) {
	c, _, now, _ := automaticFixture(t)
	stateDir, _ := c.Automatic.paths()
	next := now.Add(time.Hour)
	// Reproduce the contradictory state written before 2026.12.14.
	old := automaticState{
		SchemaVersion:   1,
		Enabled:         true,
		BootID:          autoTestBoot,
		LastCheckAt:     now,
		NextCheckAt:     &next,
		Message:         "Jeehost est à jour.",
		Error:           "release introuvable : aucune version publiée, ou dépôt privé inaccessible",
		BlockedVersions: []string{"0.1.0"},
	}
	if err := atomicfile.WriteJSON(filepath.Join(stateDir, "automatic-update.json"), old); err != nil {
		t.Fatal(err)
	}
	if s := c.Automatic.Status(); s.Message != "" || s.Error != releaseNotFound {
		t.Fatal("stale success or private repository instructions", s)
	}
	success := c.CheckVersion
	c.CheckVersion = func(context.Context, Channel) (Result, error) {
		return Result{}, errors.New("réseau indisponible")
	}
	checked(t, c)
	if c.Status().State != "error" || c.Automatic.Status().Error == "" {
		t.Fatal("failed manual check cleared the automatic error")
	}
	c.CheckVersion = success
	checked(t, c)
	if c.Status().State != "available" {
		t.Fatal(c.Status())
	}
	s := NewWebController(c.Tasks, "").Automatic.Status()
	if s.Error != "" || s.Message != "" || !s.Enabled || !slices.Equal(s.BlockedVersions, old.BlockedVersions) ||
		s.LastCheckAt == nil || !s.LastCheckAt.Equal(*now) || s.NextCheckAt == nil || !s.NextCheckAt.Equal(next) {
		t.Fatal("manual recovery changed automatic settings or did not persist", s)
	}
}

func TestManualCheckPreservesAutomaticLaunchFailure(t *testing.T) {
	c, l, now, _ := automaticFixture(t)
	ctx := context.Background()
	if err := c.Automatic.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(automaticGrace)
	l.err = errors.New("launch failed")
	if err := c.Automatic.Tick(ctx); !errors.Is(err, l.err) {
		t.Fatal("expected launch failure", err)
	}
	checked(t, c)
	if s := c.Automatic.Status(); s.Error != l.err.Error() || s.Message != "" {
		t.Fatal("lookup masked the installation failure", s)
	}
}

func TestAutomaticReplacementBlocksFailureAndClearsSuccess(t *testing.T) {
	for _, fail := range []bool{false, true} {
		t.Run(map[bool]string{false: "success", true: "rollback"}[fail], func(t *testing.T) {
			u, source, svc := fixture(t)
			u.Automatic = true
			source.release.PublishedAt = time.Now().Add(-72 * time.Hour)
			if fail {
				svc.restart = func(ctx context.Context) error {
					if svc.restarts == 1 {
						return errors.New("broken update")
					}
					svc.running = "0.1.0"
					return nil
				}
			}
			_, err := u.Run(context.Background())
			s, readErr := readAutomatic(u.StateDir)
			if readErr != nil || slices.Contains(s.BlockedVersions, "0.1.1") != fail {
				t.Fatal("wrong durable block", s, err, readErr)
			}
			if fail {
				if err == nil || !strings.Contains(err.Error(), "ancien binaire restauré") {
					t.Fatal("rollback missing", err)
				}
				downloads := source.downloads
				if _, err := u.Run(context.Background()); err == nil || !strings.Contains(err.Error(), "bloquée") || source.downloads != downloads {
					t.Fatal("failed version retried", err)
				}
				// Explicit manual installation remains available.
				u.Automatic = false
				svc.restart = func(context.Context) error { svc.running = "0.1.1"; return nil }
				if _, err := u.Run(context.Background()); err != nil {
					t.Fatal("manual override blocked", err)
				}
			} else if err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestAutomaticWorkerRevalidatesPolicyAndFailsClosed(t *testing.T) {
	u, source, _ := fixture(t)
	u.Automatic = true
	source.release.PublishedAt = time.Now().Add(-time.Hour)
	if _, err := u.Run(context.Background()); err == nil || source.downloads != 0 {
		t.Fatal("worker bypassed release age", err)
	}
	source.release.PublishedAt = time.Now().Add(-72 * time.Hour)
	source.download = func() {
		editAutomatic(u.StateDir, u.RuntimeDir, func(s *automaticState) error { s.Enabled = false; return nil })
	}
	if _, err := u.Run(context.Background()); err == nil {
		t.Fatal("disable during download ignored")
	}
	b, _ := os.ReadFile(u.Target)
	if string(b) != "old binary" {
		t.Fatal("disabled worker replaced binary")
	}
	statePath := filepath.Join(u.StateDir, "automatic-update.json")
	os.WriteFile(statePath, []byte(`{"schema_version":99}`), 0600)
	if _, err := u.Run(context.Background()); err == nil {
		t.Fatal("corrupt policy accepted")
	}
}

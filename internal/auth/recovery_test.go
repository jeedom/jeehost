package auth

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

type recoveryBackend struct {
	mu       sync.Mutex
	password string
	resets   int
	resetErr error
}

func (b *recoveryBackend) Authenticate(_ context.Context, p string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if p != b.password {
		return ErrCredentials
	}
	return nil
}
func (b *recoveryBackend) ChangePassword(ctx context.Context, p, n string) error {
	if err := b.Authenticate(ctx, p); err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.password = n
	return nil
}
func (b *recoveryBackend) ResetPassword(_ context.Context, n string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.resetErr != nil {
		return b.resetErr
	}
	b.password = n
	b.resets++
	return nil
}

func TestFactorySessionPersistsRestrictionAndRejectsOldSchema(t *testing.T) {
	for _, password := range []string{"Mjeedom96", "jeedom"} {
		t.Run(password, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "sessions.json")
			b := &testBackend{password: password}
			m, err := New(b, path, "box", nil)
			if err != nil {
				t.Fatal(err)
			}
			defer m.Close()
			token, s, err := m.Login(context.Background(), b.password, "peer")
			if err != nil || !s.MustChangePassword {
				t.Fatal("unrestricted factory login", err)
			}
			restarted, err := New(b, path, "box", nil)
			if err != nil {
				t.Fatal(err)
			}
			defer restarted.Close()
			if s, ok := restarted.Lookup(token); !ok || !s.MustChangePassword {
				t.Fatal("restriction lost at restart")
			}
			if err := m.Authorize(context.Background(), s, b.password, "peer", func() error { t.Fatal("factory session changed SSH access"); return nil }); !errors.Is(err, ErrCredentials) {
				t.Fatal(err)
			}
			if err := m.ChangePassword(context.Background(), s, b.password, "Mjeedom96", "peer"); err == nil {
				t.Fatal("factory password accepted as new password")
			}
			data, _ := os.ReadFile(path)
			data = []byte(strings.Replace(string(data), `"schema_version": 3`, `"schema_version": 2`, 1))
			data = []byte(strings.Replace(string(data), `"must_change_password": true`, `"must_change_password": false`, 1))
			if err := os.WriteFile(path, data, 0600); err != nil {
				t.Fatal(err)
			}
			old, _ := New(b, path, "box", nil)
			defer old.Close()
			if _, ok := old.Lookup(token); ok {
				t.Fatal("old sessions bypassed new restriction")
			}
			if err := m.ChangePassword(context.Background(), s, b.password, "personal-password", "peer"); err != nil {
				t.Fatal(err)
			}
			_, s, err = m.Login(context.Background(), "personal-password", "peer")
			if err != nil || s.MustChangePassword {
				t.Fatal("personal password restricted", err)
			}
			if _, ok := m.Lookup(token); ok {
				t.Fatal("factory session survived change")
			}
		})
	}
}
func TestRecoveryRequiresFreshShortPhysicalPressAndIsOneUse(t *testing.T) {
	b := &recoveryBackend{password: "old-password"}
	m, _ := New(b, "", "box", nil)
	defer m.Close()
	oldToken, oldSession, _ := m.Login(context.Background(), "old-password", "login")
	r := NewRecovery(m, func() bool { return true })
	now := time.Now()
	r.now = func() time.Time { return now }
	if r.Button("pressed", 0) {
		t.Fatal("unarmed event consumed")
	}
	token, status, err := r.Start("peer")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = r.Start("other"); !errors.Is(err, ErrRecoveryBusy) {
		t.Fatal("concurrent request", err)
	}
	if _, err = r.Finish(context.Background(), token, status.CSRF); !errors.Is(err, ErrRecovery) {
		t.Fatal("reset before physical press")
	}
	if r.Button("released", 0) {
		t.Fatal("old or standalone release approved recovery")
	}
	if !r.Button("pressed", 0) {
		t.Fatal("press not captured")
	}
	now = now.Add(3 * time.Second)
	if !r.Button("released", 3) {
		t.Fatal("long press leaked into manufacturer action")
	}
	if s, _ := r.Status(token); s.Approved {
		t.Fatal("long press granted recovery")
	}
	r.Button("pressed", 0)
	now = now.Add(100 * time.Millisecond)
	r.Button("released", 0)
	if s, err := r.Status(token); err != nil || !s.Approved {
		t.Fatal("short press not approved", err)
	}
	if _, err = r.Finish(context.Background(), strings.Repeat("a", 64), status.CSRF); !errors.Is(err, ErrRecovery) {
		t.Fatal("foreign browser consumed grant")
	}
	if _, err = r.Finish(context.Background(), token, strings.Repeat("b", 64)); !errors.Is(err, ErrRecovery) {
		t.Fatal("missing CSRF consumed grant")
	}
	var wg sync.WaitGroup
	results := make(chan string, 8)
	for i := 0; i < 8; i++ {
		wg.Go(func() { p, _ := r.Finish(context.Background(), token, status.CSRF); results <- p })
	}
	wg.Wait()
	close(results)
	var password string
	for p := range results {
		if p != "" {
			if password != "" {
				t.Fatal("grant reused")
			}
			password = p
		}
	}
	if !regexp.MustCompile(`^[A-Za-z0-9]{5}-[A-Za-z0-9]{5}-[A-Za-z0-9]{5}$`).MatchString(password) || b.resets != 1 {
		t.Fatal("missing or repeated password reset")
	}
	if _, err = r.Status(token); !errors.Is(err, ErrRecovery) {
		t.Fatal("consumed grant remains accessible")
	}
	if _, ok := m.Lookup(oldToken); ok {
		t.Fatal("session survived recovery")
	}
	select {
	case <-oldSession.Context().Done():
	default:
		t.Fatal("console survived recovery")
	}
	if _, _, err := m.Login(context.Background(), password, "new-login"); err != nil {
		t.Fatal("new password unusable", err)
	}
}
func TestRecoveryExpiryCancellationAndUnavailableHardware(t *testing.T) {
	m, _ := New(&recoveryBackend{password: "old-password"}, "", "box", nil)
	defer m.Close()
	enabled := false
	r := NewRecovery(m, func() bool { return enabled })
	if _, _, err := r.Start("peer"); !errors.Is(err, ErrRecoveryUnavailable) {
		t.Fatal("missing hardware accepted")
	}
	enabled = true
	now := time.Now()
	r.now = func() time.Time { return now }
	token, status, _ := r.Start("peer")
	r.Button("pressed", 0)
	if err := r.Cancel(token, "wrong"); !errors.Is(err, ErrRecovery) {
		t.Fatal("foreign cancellation")
	}
	if err := r.Cancel(token, status.CSRF); err != nil {
		t.Fatal(err)
	}
	if _, _, err := r.Start("peer"); !errors.Is(err, ErrRecoveryBusy) {
		t.Fatal("captured press reassigned")
	}
	if !r.Button("released", 20) {
		t.Fatal("cancelled request allowed shutdown on release")
	}
	token, status, _ = r.Start("peer")
	r.Button("pressed", 0)
	now = now.Add(RecoveryLifetime + time.Second)
	if !r.Button("released", 121) {
		t.Fatal("expired request allowed factory reset on release")
	}
	if _, err := r.Finish(context.Background(), token, status.CSRF); !errors.Is(err, ErrRecovery) {
		t.Fatal("expired reset grant")
	}
	if _, _, err := r.Start("other"); !errors.Is(err, ErrRecoveryCooldown) {
		t.Fatal("expired request restarted without cooldown", err)
	}
	now = now.Add(recoveryCooldownFactor * (RecoveryLifetime + time.Second))
	token, status, _ = r.Start("peer")
	r.Button("pressed", 0)
	now = now.Add(100 * time.Millisecond)
	r.Button("released", 0)
	enabled = false
	if _, err := r.Finish(context.Background(), token, status.CSRF); !errors.Is(err, ErrRecoveryUnavailable) {
		t.Fatal("hardware disappeared before reset")
	}
}

func TestRecoveryBackendFailureConsumesOnlyTheGrant(t *testing.T) {
	b := &recoveryBackend{password: "personal-password", resetErr: ErrUnavailable}
	m, _ := New(b, "", "box", nil)
	defer m.Close()
	old, _, err := m.Login(context.Background(), b.password, "owner")
	if err != nil {
		t.Fatal(err)
	}
	r := NewRecovery(m, func() bool { return true })
	token, status, err := r.Start("peer")
	if err != nil {
		t.Fatal(err)
	}
	r.Button("pressed", 0)
	r.Button("released", 0)
	if _, err := r.Finish(context.Background(), token, status.CSRF); !errors.Is(err, ErrUnavailable) {
		t.Fatal("backend failure was misreported", err)
	}
	if _, err := r.Finish(context.Background(), token, status.CSRF); !errors.Is(err, ErrRecovery) {
		t.Fatal("failed grant was reusable", err)
	}
	if _, ok := m.Lookup(old); !ok || b.password != "personal-password" {
		t.Fatal("failed backend operation changed credentials")
	}
}
func TestRecoveryRejectsChangedAccount(t *testing.T) {
	stamp := "old"
	m, _ := New(&recoveryBackend{password: "old-password"}, "", "box", func() string { return stamp })
	defer m.Close()
	r := NewRecovery(m, func() bool { return true })
	token, s, _ := r.Start("peer")
	r.Button("pressed", 0)
	r.Button("released", 0)
	stamp = "changed"
	if _, err := r.Finish(context.Background(), token, s.CSRF); !errors.Is(err, ErrRecovery) {
		t.Fatal("stale grant overwrote a new password")
	}
}

func TestRecoveryRejectsUnownedRequestsBeforeCheckingHardware(t *testing.T) {
	accountChecks, hardwareChecks := 0, 0
	m, _ := New(&recoveryBackend{password: "personal-password"}, "", "box", func() string { accountChecks++; return "unchanged" })
	defer m.Close()
	r := NewRecovery(m, func() bool { hardwareChecks++; return true })
	for _, action := range []string{"pressed", "released"} {
		if r.Button(action, 0) {
			t.Fatal("unarmed button consumed")
		}
	}
	if hardwareChecks != 0 {
		t.Fatal("unarmed button touched the filesystem")
	}
	token, _, err := r.Start("owner")
	if err != nil {
		t.Fatal(err)
	}
	accountBaseline, hardwareBaseline := accountChecks, hardwareChecks
	foreign := strings.Repeat("0", 64)
	if foreign == token {
		foreign = strings.Repeat("1", 64)
	}
	if _, err := r.Status(foreign); !errors.Is(err, ErrRecovery) {
		t.Fatal(err)
	}
	if _, err := r.Finish(context.Background(), foreign, ""); !errors.Is(err, ErrRecovery) {
		t.Fatal(err)
	}
	if _, ok := m.Lookup(foreign); ok {
		t.Fatal("foreign session accepted")
	}
	if accountChecks != accountBaseline || hardwareChecks != hardwareBaseline {
		t.Fatal("foreign request caused filesystem checks")
	}
	if _, err := r.Status(token); err != nil {
		t.Fatal(err)
	}
	if hardwareChecks != hardwareBaseline+1 {
		t.Fatal("owning request skipped hardware validation")
	}
}

func TestRecoveryKeepsFullGrantForLatePressAndRateLimitsRestarts(t *testing.T) {
	m, _ := New(&recoveryBackend{password: "personal-password"}, "", "box", nil)
	defer m.Close()
	r := NewRecovery(m, func() bool { return true })
	now := time.Now()
	r.now = func() time.Time { return now }
	token, status, err := r.Start("peer")
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(RecoveryLifetime - 200*time.Millisecond)
	r.Button("pressed", 0)
	now = now.Add(100 * time.Millisecond)
	r.Button("released", 0)
	now = now.Add(RecoveryGrantLifetime - time.Second)
	if _, err := r.Finish(context.Background(), token, status.CSRF); err != nil {
		t.Fatal("late press lost its full grant", err)
	}
	for i := 0; i < 3; i++ {
		token, status, err = r.Start("peer")
		if err != nil {
			t.Fatal(err)
		}
		if err := r.Cancel(token, status.CSRF); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := r.Start("peer"); !errors.Is(err, ErrLimited) {
		t.Fatal("recovery restart quota bypassed")
	}
	now = now.Add(time.Minute)
	if _, _, err := r.Start("peer"); err != nil {
		t.Fatal("expired quota was not cleared", err)
	}
}

// A LAN host cannot keep a request pending continuously while waiting for an
// unrelated press: each unused request delays the next one for twice its age.
func TestRecoveryCooldownBoundsPendingTimeAndLogsWithoutSecrets(t *testing.T) {
	m, _ := New(&recoveryBackend{password: "personal-password"}, "", "box", nil)
	defer m.Close()
	r := NewRecovery(m, func() bool { return true })
	var output strings.Builder
	r.Logger = slog.New(slog.NewTextHandler(&output, nil))
	now := time.Now()
	r.now = func() time.Time { return now }
	token, status, err := r.Start("attacker-1")
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(RecoveryLifetime - time.Second)
	if err := r.Cancel(token, status.CSRF); err != nil {
		t.Fatal(err)
	}
	// The cooldown is global: another address does not bypass it.
	if _, _, err := r.Start("attacker-2"); !errors.Is(err, ErrRecoveryCooldown) {
		t.Fatal("cancelled request restarted immediately", err)
	}
	now = now.Add(recoveryCooldownFactor*(RecoveryLifetime-time.Second) - time.Second)
	if _, _, err := r.Start("attacker-2"); !errors.Is(err, ErrRecoveryCooldown) {
		t.Fatal("cooldown shorter than expected", err)
	}
	now = now.Add(time.Second)
	token, status, err = r.Start("owner")
	if err != nil {
		t.Fatal(err)
	}
	// A quick close by mistake only costs a proportionally short wait.
	now = now.Add(2 * time.Second)
	if err := r.Cancel(token, status.CSRF); err != nil {
		t.Fatal(err)
	}
	now = now.Add(recoveryCooldownFactor * 2 * time.Second)
	token, status, err = r.Start("owner")
	if err != nil {
		t.Fatal(err)
	}
	r.Button("pressed", 0)
	now = now.Add(100 * time.Millisecond)
	r.Button("released", 0)
	password, err := r.Finish(context.Background(), token, status.CSRF)
	if err != nil {
		t.Fatal(err)
	}
	// A completed recovery does not delay the next one.
	if _, _, err := r.Start("owner"); err != nil {
		t.Fatal(err)
	}
	logs := output.String()
	for _, want := range []string{"créée", "approuvée", "remplacé", "attacker-1"} {
		if !strings.Contains(logs, want) {
			t.Fatal("missing log", want, logs)
		}
	}
	if strings.Contains(logs, token) || strings.Contains(logs, status.CSRF) || strings.Contains(logs, password) {
		t.Fatal("secret logged", logs)
	}
}

func TestNativePhysicalPressBelongsToCurrentRequest(t *testing.T) {
	m, _ := New(&recoveryBackend{password: "old-password"}, "", "box", nil)
	defer m.Close()
	available := true
	r := NewRecovery(m, func() bool { return available })
	start := time.Now()
	now := start
	r.now = func() time.Time { return now }
	token, request, err := r.Start("peer")
	if err != nil {
		t.Fatal(err)
	}
	now = start.Add(time.Minute)
	for _, pair := range [][2]time.Time{
		{start.Add(-time.Millisecond), start.Add(time.Millisecond)},
		{start, start.Add(time.Second)},
		{now, now.Add(time.Millisecond)},
		{now, now.Add(-time.Millisecond)},
		{start, start.Add(time.Millisecond)}, // buffered beyond the grant lifetime
	} {
		r.PhysicalPress(pair[0], pair[1])
	}
	available = false
	r.PhysicalPress(now.Add(-time.Millisecond), now)
	available = true
	if got, err := r.Status(token); err != nil || got.Approved {
		t.Fatal(got, err)
	}
	r.PhysicalPress(now.Add(-300*time.Millisecond), now)
	if got, err := r.Status(token); err != nil || !got.Approved {
		t.Fatal(got, err)
	}
	if _, err := r.Finish(context.Background(), token, request.CSRF); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Finish(context.Background(), token, request.CSRF); !errors.Is(err, ErrRecovery) {
		t.Fatal(err)
	}
}

func TestRecoveryWaitingIndicator(t *testing.T) {
	m, _ := New(&recoveryBackend{password: "old-password"}, "", "box", nil)
	defer m.Close()
	r := NewRecovery(m, func() bool { return true })
	now := time.Now()
	r.now = func() time.Time { return now }
	var deadline time.Time
	r.OnWaiting = func(until time.Time) { deadline = until }
	for _, action := range []string{"cancel", "expire", "approve"} {
		token, s, err := r.Start("peer")
		if err != nil || deadline != s.Expires || deadline.IsZero() {
			t.Fatal(action, deadline, err)
		}
		if err := r.Cancel(token, "wrong"); err == nil || deadline != s.Expires {
			t.Fatal("invalid cancel affected indication")
		}
		switch action {
		case "cancel":
			if err := r.Cancel(token, s.CSRF); err != nil {
				t.Fatal(err)
			}
		case "expire":
			now = now.Add(RecoveryLifetime)
			if _, err := r.Status(token); !errors.Is(err, ErrRecovery) {
				t.Fatal(err)
			}
		case "approve":
			now = now.Add(500 * time.Millisecond)
			r.PhysicalPress(now.Add(-time.Millisecond), now)
		}
		if !deadline.IsZero() {
			t.Fatal(action, deadline)
		}
		now = now.Add(time.Hour)
	}
}

package auth

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type testBackend struct {
	password string
	calls    int
}

func (b *testBackend) Authenticate(_ context.Context, password string) error {
	b.calls++
	if password != b.password {
		return ErrCredentials
	}
	return nil
}
func (b *testBackend) ChangePassword(ctx context.Context, current, next string) error {
	if err := b.Authenticate(ctx, current); err != nil {
		return err
	}
	b.password = next
	return nil
}
func TestSessionsPersistWithoutPasswordsAndExpireAbsolutely(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sessions.json")
	backend := &testBackend{password: "initial-root-password"}
	m, err := New(backend, path, "box-A", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	token, s, err := m.Login(context.Background(), backend.password, "client")
	if err != nil {
		t.Fatal(err)
	}
	if s.Expires.Sub(m.now()) > Lifetime || s.CSRF == "" || s.ID == token {
		t.Fatal("invalid session", s)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), token) || strings.Contains(string(data), backend.password) {
		t.Fatal("secret persisted")
	}
	info, _ := os.Stat(path)
	if info.Mode().Perm() != 0600 {
		t.Fatal("private permissions")
	}
	restarted, err := New(backend, path, "box-A", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.Close()
	again, ok := restarted.Lookup(token)
	if !ok || again.CSRF != s.CSRF || !again.Expires.Equal(s.Expires) {
		t.Fatal("restart lost session")
	}
	restarted.now = func() time.Time { return s.Expires.Add(time.Second) }
	if _, ok := restarted.Lookup(token); ok {
		t.Fatal("expired session accepted")
	}
	select {
	case <-again.Context().Done():
	default:
		t.Fatal("expired console not canceled")
	}
	clone, err := New(backend, path, "box-B", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer clone.Close()
	if _, ok := clone.Lookup(token); ok {
		t.Fatal("cloned session accepted")
	}
}
func TestPasswordRevokesAllSessionsAndExternalChanges(t *testing.T) {
	backend := &testBackend{password: "initial-root-password"}
	stamp := "one"
	m, err := New(backend, "", "box", func() string { return stamp })
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	token, s, _ := m.Login(context.Background(), backend.password, "one")
	other, s2, _ := m.Login(context.Background(), backend.password, "two")
	if err := m.ChangePassword(context.Background(), s, "wrong", "new-root-password", "one"); !errors.Is(err, ErrCredentials) {
		t.Fatal(err)
	}
	if _, ok := m.Lookup(token); !ok {
		t.Fatal("bad current password revoked session")
	}
	if err := m.ChangePassword(context.Background(), s, backend.password, "new-root-password", "one"); err != nil {
		t.Fatal(err)
	}
	for _, token := range []string{token, other} {
		if _, ok := m.Lookup(token); ok {
			t.Fatal("old session survived password change")
		}
	}
	select {
	case <-s2.Context().Done():
	default:
		t.Fatal("console survived password change")
	}
	token, s, _ = m.Login(context.Background(), backend.password, "three")
	stamp = "external-password-change"
	if _, ok := m.Lookup(token); ok {
		t.Fatal("external account change ignored")
	}
	select {
	case <-s.Context().Done():
	default:
		t.Fatal("external change did not cancel console")
	}
}
func TestLoginRateLimitAndLogout(t *testing.T) {
	backend := &testBackend{password: "valid-password"}
	m, _ := New(backend, "", "box", nil)
	defer m.Close()
	start := time.Now()
	now := start
	m.now = func() time.Time { return now }
	for i := 0; i < 5; i++ {
		now = start.Add(time.Duration(i) * time.Minute)
		if _, _, err := m.Login(context.Background(), "wrong", "peer"); !errors.Is(err, ErrCredentials) {
			t.Fatal(err)
		}
	}
	if _, _, err := m.Login(context.Background(), backend.password, "peer"); !errors.Is(err, ErrLimited) {
		t.Fatal(err)
	}
	if backend.calls != 5 {
		t.Fatal("limited request reached PAM")
	}
	now = start.Add(5*time.Minute - time.Nanosecond)
	if _, _, err := m.Login(context.Background(), backend.password, "peer"); !errors.Is(err, ErrLimited) || backend.calls != 5 {
		t.Fatal("quota expired before five minutes", err, backend.calls)
	}
	now = start.Add(5 * time.Minute)
	if _, _, err := m.Login(context.Background(), backend.password, "peer"); err != nil {
		t.Fatal("limited attempts extended the original window", err)
	}
	token, s, err := m.Login(context.Background(), backend.password, "another")
	if err != nil {
		t.Fatal(err)
	}
	if err = m.Logout(s.ID); err != nil {
		t.Fatal(err)
	}
	if _, ok := m.Lookup(token); ok {
		t.Fatal("logout ignored")
	}
}

func TestFactoryPasswordDetectionIsExact(t *testing.T) {
	for _, password := range []string{"Mjeedom96", "jeedom"} {
		if !IsFactoryPassword(password) {
			t.Fatalf("factory password %q was not recognized", password)
		}
	}
	for _, password := range []string{"", "Jeedom", " jeedom", "jeedom ", "Mjeedom96!", "personal-password"} {
		if IsFactoryPassword(password) {
			t.Fatalf("personal password %q was classified as factory", password)
		}
	}
}

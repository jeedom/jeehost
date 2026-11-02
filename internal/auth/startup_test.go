package auth

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type startupBackend struct {
	testBackend
	authError, changeError error
}

func (b *startupBackend) Authenticate(ctx context.Context, p string) error {
	if b.authError != nil {
		return b.authError
	}
	return b.testBackend.Authenticate(ctx, p)
}
func (b *startupBackend) ChangePassword(ctx context.Context, p, n string) error {
	if b.changeError != nil {
		return b.changeError
	}
	return b.testBackend.ChangePassword(ctx, p, n)
}
func TestStartupRetiresFactoryPasswordOnlyWithRecovery(t *testing.T) {
	for _, tc := range []struct {
		name, password         string
		recovery               bool
		authError, changeError error
		changed                bool
		want                   error
	}{
		{name: "Luna factory", password: factoryPassword, recovery: true, changed: true},
		{name: "Luna jeedom default", password: "jeedom", recovery: true, changed: true},
		{name: "personal password", password: "personal-root-password", recovery: true},
		{name: "other machine", password: factoryPassword},
		{name: "jeedom without physical recovery", password: "jeedom"},
		{name: "locked account", password: factoryPassword, recovery: true, authError: ErrCredentials},
		{name: "PAM unavailable", password: factoryPassword, recovery: true, authError: ErrUnavailable, want: ErrUnavailable},
		{name: "password policy failure", password: factoryPassword, recovery: true, changeError: ErrUnavailable, want: ErrUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := &startupBackend{testBackend: testBackend{password: tc.password}, authError: tc.authError, changeError: tc.changeError}
			path := filepath.Join(t.TempDir(), "sessions.json")
			m, err := New(b, path, "fixture", nil)
			if err != nil {
				t.Fatal(err)
			}
			defer m.Close()
			changed, err := m.RetireFactoryPassword(context.Background(), func() bool { return tc.recovery })
			if changed != tc.changed || !errors.Is(err, tc.want) {
				t.Fatal(changed, err)
			}
			if !changed {
				if b.password != tc.password {
					t.Fatal("account changed without authorization")
				}
				if !tc.recovery && b.calls != 0 {
					t.Fatal("PAM called without a recovery button")
				}
				return
			}
			if len(b.password) != 17 || IsFactoryPassword(b.password) {
				t.Fatal("invalid generated password")
			}
			data, err := os.ReadFile(path)
			if err != nil || strings.Contains(string(data), b.password) {
				t.Fatal("secret persisted", err)
			}
			before := b.password
			changed, err = m.RetireFactoryPassword(context.Background(), func() bool { return true })
			if changed || err != nil || b.password != before {
				t.Fatal("restart changed personal password", err)
			}
		})
	}
}
func TestStartupRevokesSessionsAndRecoveryStillWorks(t *testing.T) {
	b := &recoveryBackend{password: factoryPassword}
	m, err := New(b, "", "fixture", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	token, session, err := m.Login(context.Background(), factoryPassword, "peer")
	if err != nil {
		t.Fatal(err)
	}
	changed, err := m.RetireFactoryPassword(context.Background(), func() bool { return true })
	if !changed || err != nil {
		t.Fatal(changed, err)
	}
	if _, ok := m.Lookup(token); ok {
		t.Fatal("factory session survived")
	}
	select {
	case <-session.Context().Done():
	default:
		t.Fatal("console context survived")
	}
	if _, _, err := m.Login(context.Background(), factoryPassword, "peer"); !errors.Is(err, ErrCredentials) {
		t.Fatal("factory password still accepted")
	}
	r := NewRecovery(m, func() bool { return true })
	recoveryToken, status, err := r.Start("peer")
	if err != nil {
		t.Fatal(err)
	}
	r.Button("pressed", 0)
	r.Button("released", 0)
	password, err := r.Finish(context.Background(), recoveryToken, status.CSRF)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := m.Login(context.Background(), password, "peer"); err != nil {
		t.Fatal("physical recovery cannot log in", err)
	}
}
func TestStartupPreservesPasswordIfButtonDisappears(t *testing.T) {
	b := &testBackend{password: factoryPassword}
	m, _ := New(b, "", "fixture", nil)
	defer m.Close()
	checks := 0
	changed, err := m.RetireFactoryPassword(context.Background(), func() bool { checks++; return checks == 1 })
	if changed || !errors.Is(err, ErrRecoveryUnavailable) || b.password != factoryPassword {
		t.Fatal("recovery lost during password change", changed, err)
	}
}

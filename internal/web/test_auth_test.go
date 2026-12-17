package web

import (
	"context"
	"crypto/tls"
	"net/http"
	"testing"

	"github.com/jeedom/jeehost/internal/auth"
)

type testAuthBackend struct{}

func (testAuthBackend) Authenticate(context.Context, string) error           { return nil }
func (testAuthBackend) ChangePassword(context.Context, string, string) error { return nil }

// Existing feature tests run inside an authenticated HTTPS session. Boundary
// tests in auth_test.go use New directly and never bypass authentication.
func newTestHandler(t *testing.T, options Options) (http.Handler, error) {
	t.Helper()
	sessions, err := auth.New(testAuthBackend{}, "", "test", nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(sessions.Close)
	options.Auth = sessions
	token, _, err := sessions.Login(context.Background(), "fixture", "fixture")
	if err != nil {
		t.Fatal(err)
	}
	handler, err := New(options)
	if err != nil {
		return nil, err
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.TLS = &tls.ConnectionState{}
		if origin := r.Header.Get("Origin"); origin == "http://"+r.Host {
			r.Header.Set("Origin", "https://"+r.Host)
		}
		r.AddCookie(&http.Cookie{Name: sessionCookie, Value: token})
		handler.ServeHTTP(w, r)
	}), nil
}

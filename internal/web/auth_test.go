package web

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jeedom/jeehost/internal/auth"
	"github.com/jeedom/jeehost/internal/tasks"
)

func TestOnlyAuthenticatedBrowserStatusRenewsObservationActivity(t *testing.T) {
	sessions, err := auth.New(&passwordBackend{password: "root-password"}, "", "test", nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(sessions.Close)
	token, session, err := sessions.Login(context.Background(), "root-password", "test")
	if err != nil {
		t.Fatal(err)
	}
	visits := 0
	h, err := New(Options{Auth: sessions, Tasks: tasks.New(t.TempDir(), t.TempDir()), Snapshot: func() Status { return Status{} }, ViewActivity: func() { visits++ }})
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name, path             string
		cookie, local, foreign bool
		code, wantVisits       int
	}{
		{name: "anonymous", path: "/api/v1/status", code: 401},
		{name: "public health probe", path: "/api/v1/health", code: 200},
		{name: "local CLI", path: "/api/v1/status", local: true, code: 200},
		{name: "foreign origin", path: "/api/v1/status", cookie: true, foreign: true, code: 403},
		{name: "session probe", path: "/api/v1/session", cookie: true, code: 200},
		{name: "browser", path: "/api/v1/status", cookie: true, code: 200, wantVisits: 1},
		{name: "another browser poll", path: "/api/v1/status", cookie: true, code: 200, wantVisits: 2},
	} {
		t.Run(test.name, func(t *testing.T) {
			r := httptest.NewRequest("GET", "https://127.0.0.1:81"+test.path, nil)
			if test.cookie {
				r.AddCookie(&http.Cookie{Name: sessionCookie, Value: token})
			}
			if test.local {
				r = r.WithContext(context.WithValue(r.Context(), http.LocalAddrContextKey, &net.UnixAddr{Name: "control.sock", Net: "unix"}))
			}
			if test.foreign {
				r.Header.Set("Origin", "https://attacker.example")
			}
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != test.code || visits != test.wantVisits {
				t.Fatal(w.Code, visits, w.Body)
			}
		})
	}
	if err := sessions.Logout(session.ID); err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("GET", "https://127.0.0.1:81/api/v1/status", nil)
	r.AddCookie(&http.Cookie{Name: sessionCookie, Value: token})
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 401 || visits != 2 {
		t.Fatal("revoked session kept background collection active", w.Code, visits)
	}
}

type passwordBackend struct {
	password string
	calls    int
}

func TestPrivateCookieKeepsSubsecondLifetime(t *testing.T) {
	w := httptest.NewRecorder()
	setPrivateCookie(w, sessionCookie, "short-lived", time.Now().Add(500*time.Millisecond))
	cookies := w.Result().Cookies()
	if len(cookies) != 1 || cookies[0].MaxAge != 1 {
		t.Fatal("short credential lost its expiry", cookies)
	}
}

func (b *passwordBackend) Authenticate(_ context.Context, password string) error {
	b.calls++
	if password != b.password {
		return auth.ErrCredentials
	}
	return nil
}
func (b *passwordBackend) ChangePassword(ctx context.Context, current, next string) error {
	if err := b.Authenticate(ctx, current); err != nil {
		return err
	}
	b.password = next
	return nil
}
func TestAuthenticationProtectsEveryPrivateRoute(t *testing.T) {
	backend := &passwordBackend{password: "initial-root-password"}
	sessions, _ := auth.New(backend, "", "test", nil)
	t.Cleanup(sessions.Close)
	h, err := New(Options{Auth: sessions, Tasks: tasks.New(t.TempDir(), t.TempDir()), Snapshot: func() Status { return Status{} }})
	if err != nil {
		t.Fatal(err)
	}
	call := func(method, path, body, csrf string, cookie *http.Cookie, secure bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "https://127.0.0.1:81"+path, strings.NewReader(body))
		r.RemoteAddr = "127.0.0.1:1000"
		r.Header.Set("Content-Type", "application/json")
		if secure {
			r.TLS = &tls.ConnectionState{}
		} else {
			r.TLS = nil
		}
		if csrf != "" {
			r.Header.Set("X-Jeehost-CSRF", csrf)
		}
		if cookie != nil {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	for _, path := range []string{"/api/v1/status", "/api/v1/metrics", "/api/v1/tasks", "/api/v1/backups", "/api/v1/backups/file.tar.gz", "/api/v1/host/hardware", "/api/v1/jeedom/accounts", "/api/v1/logs", "/api/v1/logs/download", "/api/v1/network/status", "/api/v1/hotspot/password", "/api/v1/console/ws", "/api/v1/tls", "/api/v1/services/catalog"} {
		if w := call("GET", path, "", "", nil, true); w.Code != 401 {
			t.Fatal("anonymous route", path, w.Code)
		}
	}
	if w := call("POST", "/api/v1/auth/login", `{"username":"root","password":"initial-root-password"}`, "", nil, false); w.Code != 426 || backend.calls != 0 {
		t.Fatal("cleartext login reached PAM", w.Code)
	}
	for _, username := range []string{"admin", "debian", "Root", "ROOT", " root", "root ", "root\u0000", "0", ""} {
		body, err := json.Marshal(map[string]string{"username": username, "password": backend.password})
		if err != nil {
			t.Fatal(err)
		}
		w := call("POST", "/api/v1/auth/login", string(body), "", nil, true)
		if w.Code != 401 || backend.calls != 0 || len(w.Result().Cookies()) != 0 {
			t.Fatalf("non-root login %q accepted or reached PAM: %d", username, w.Code)
		}
	}
	if w := call("POST", "/api/v1/auth/login", `{"username":"root","password":"wrong"}`, "", nil, true); w.Code != 401 {
		t.Fatal("wrong password", w.Code)
	}
	w := call("POST", "/api/v1/auth/login", `{"username":"root","password":"initial-root-password"}`, "", nil, true)
	if w.Code != 200 || strings.Contains(w.Body.String(), backend.password) {
		t.Fatal(w.Code, w.Body)
	}
	cookies := w.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatal("missing session cookie")
	}
	cookie := cookies[0]
	if !cookie.HttpOnly || !cookie.Secure || cookie.Path != "/" || cookie.Domain != "" || cookie.SameSite != http.SameSiteStrictMode || cookie.MaxAge < 86390 || cookie.MaxAge > 86400 {
		t.Fatal("unsafe cookie", cookie)
	}
	var session struct {
		CSRF string `json:"csrf_token"`
	}
	json.Unmarshal(w.Body.Bytes(), &session)
	if w = call("GET", "/api/v1/status", "", "", cookie, true); w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	if w = call("POST", "/api/v1/auth/logout", "{}", "", cookie, true); w.Code != 403 {
		t.Fatal("logout missing CSRF", w.Code)
	}
	if w = call("POST", "/api/v1/auth/password", `{"current":"wrong","password":"new-root-password","confirmation":"new-root-password"}`, session.CSRF, cookie, true); w.Code != 401 {
		t.Fatal(w.Code, w.Body)
	}
	if w = call("POST", "/api/v1/auth/password", `{"current":"initial-root-password","password":"new-root-password","confirmation":"new-root-password"}`, session.CSRF, cookie, true); w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	if w = call("GET", "/api/v1/status", "", "", cookie, true); w.Code != 401 {
		t.Fatal("revoked cookie still works", w.Code)
	}
	if w = call("POST", "/api/v1/auth/login", `{"username":"root","password":"new-root-password"}`, "", nil, true); w.Code != 200 {
		t.Fatal("new password login", w.Code)
	}
	cookie = w.Result().Cookies()[0]
	json.Unmarshal(w.Body.Bytes(), &session)
	if w = call("POST", "/api/v1/auth/logout", "{}", session.CSRF, cookie, true); w.Code != 200 || w.Result().Cookies()[0].MaxAge != -1 {
		t.Fatal("logout failed", w.Code)
	}
	if w = call("GET", "/api/v1/status", "", "", cookie, true); w.Code != 401 {
		t.Fatal("logged out session works")
	}
}
func TestLoginRateLimitResponse(t *testing.T) {
	backend := &passwordBackend{password: "correct-root-password"}
	sessions, err := auth.New(backend, "", "box", nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(sessions.Close)
	h, err := New(Options{Auth: sessions, Snapshot: func() Status { return Status{} }})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 6; i++ {
		r := httptest.NewRequest("POST", "https://127.0.0.1:81/api/v1/auth/login", strings.NewReader(`{"username":"root","password":"wrong"}`))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if i < 5 {
			if w.Code != http.StatusUnauthorized {
				t.Fatal("attempt refused before quota", i, w.Code)
			}
		} else if w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") != "300" || backend.calls != 5 {
			t.Fatal("incorrect five-minute limit response", w.Code, w.Header(), backend.calls)
		}
	}
	w := httptest.NewRecorder()
	recoveryFailure(w, auth.ErrLimited)
	if w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") != "60" {
		t.Fatal("physical recovery limit changed", w.Code, w.Header())
	}
}

func TestExternalNavigationOnlyOpensPublicEntryPage(t *testing.T) {
	sessions, err := auth.New(&passwordBackend{password: "correct-root-password"}, "", "box", nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(sessions.Close)
	h, err := New(Options{Auth: sessions, Snapshot: func() Status { return Status{} }})
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name, method, target, site, mode, dest, user, origin string
		status                                               int
	}{
		{"login logo", "GET", "https://127.0.0.1:81/jeedom-symbol.svg", "same-origin", "no-cors", "image", "", "", 200},
		{"login font", "GET", "https://127.0.0.1:81/fonts/lato-400-latin.woff2", "same-origin", "cors", "font", "", "https://127.0.0.1:81", 200},
		{"link", "GET", "https://127.0.0.1:81/", "cross-site", "navigate", "document", "?1", "", 200},
		{"other port", "GET", "https://127.0.0.1:81/", "same-site", "navigate", "document", "?1", "", 200},
		{"automatic navigation", "GET", "https://127.0.0.1:81/", "cross-site", "navigate", "document", "", "", 403},
		{"iframe", "GET", "https://127.0.0.1:81/", "cross-site", "navigate", "iframe", "?1", "", 403},
		{"fetch", "GET", "https://127.0.0.1:81/", "cross-site", "cors", "empty", "", "", 403},
		{"api navigation", "GET", "https://127.0.0.1:81/api/v1/status", "cross-site", "navigate", "document", "?1", "", 403},
		{"script", "GET", "https://127.0.0.1:81/app.js", "cross-site", "no-cors", "script", "", "", 403},
		{"form", "POST", "https://127.0.0.1:81/", "cross-site", "navigate", "document", "?1", "", 403},
		{"foreign origin", "GET", "https://127.0.0.1:81/", "cross-site", "navigate", "document", "?1", "https://attacker.example", 403},
		{"foreign host", "GET", "https://attacker.example/", "cross-site", "navigate", "document", "?1", "", 403},
		{"plain HTTP", "GET", "http://127.0.0.1:81/", "cross-site", "navigate", "document", "?1", "", 426},
	} {
		t.Run(test.name, func(t *testing.T) {
			r := httptest.NewRequest(test.method, test.target, nil)
			r.Header.Set("Sec-Fetch-Site", test.site)
			r.Header.Set("Sec-Fetch-Mode", test.mode)
			r.Header.Set("Sec-Fetch-Dest", test.dest)
			r.Header.Set("Sec-Fetch-User", test.user)
			r.Header.Set("Origin", test.origin)
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != test.status {
				t.Fatalf("got %d want %d: %s", w.Code, test.status, w.Body)
			}
			if w.Code == http.StatusOK && (w.Header().Get("X-Frame-Options") != "DENY" ||
				!strings.Contains(w.Header().Get("Content-Security-Policy"), "frame-ancestors 'none'")) {
				t.Fatal("entry document lost its frame restrictions")
			}
		})
	}
}

func TestLoginOriginCookieIsolationAndPageCSP(t *testing.T) {
	sessions, _ := auth.New(&passwordBackend{password: "correct-root-password"}, "", "box", nil)
	t.Cleanup(sessions.Close)
	h, err := New(Options{Auth: sessions, Snapshot: func() Status { return Status{} }})
	if err != nil {
		t.Fatal(err)
	}
	for _, headers := range []map[string]string{{"Origin": "https://attacker.example"}, {"Sec-Fetch-Site": "cross-site"}} {
		r := httptest.NewRequest("POST", "https://127.0.0.1:81/api/v1/auth/login", strings.NewReader(`{"username":"root","password":"correct-root-password"}`))
		r.Header.Set("Content-Type", "application/json")
		for k, v := range headers {
			r.Header.Set(k, v)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 403 {
			t.Fatal("foreign login", w.Code)
		}
	}
	token, _, _ := sessions.Login(context.Background(), "correct-root-password", "test")
	r := httptest.NewRequest("GET", "https://127.0.0.1:81/api/v1/status", nil)
	r.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 401 {
		t.Fatal("API bearer accepted as web session")
	}
	for _, first := range []string{"", "other-token"} {
		r = httptest.NewRequest("GET", "https://127.0.0.1:81/api/v1/session", nil)
		r.Header.Set("Cookie", sessionCookie+"="+first+"; "+sessionCookie+"="+token)
		w = httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if !strings.Contains(w.Body.String(), `"authenticated":false`) {
			t.Fatal("duplicate session cookie accepted")
		}
	}
	r = httptest.NewRequest("GET", "https://127.0.0.1:81/", nil)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 200 || strings.Contains(w.Body.String(), "{{JEEHOST_CSP_NONCE}}") || !strings.Contains(w.Header().Get("Content-Security-Policy"), "'nonce-") || strings.Contains(w.Header().Get("Content-Security-Policy"), "unsafe-inline") {
		t.Fatal("page CSP", w.Code)
	}
	if _, err = New(Options{}); err == nil {
		t.Fatal("authentication can be disabled accidentally")
	}
}

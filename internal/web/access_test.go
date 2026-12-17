package web

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jeedom/jeehost/internal/auth"
	"github.com/jeedom/jeehost/internal/sshkeys"
)

type resetBackend struct{ passwordBackend }

func (b *resetBackend) ResetPassword(_ context.Context, p string) error { b.password = p; return nil }

func TestFactorySessionCannotReachConsoleDownloadsOrSSHKeys(t *testing.T) {
	for _, password := range []string{"Mjeedom96", "jeedom"} {
		t.Run(password, func(t *testing.T) {
			b := &passwordBackend{password: password}
			sessions, _ := auth.New(b, "", "box", nil)
			defer sessions.Close()
			h, _ := New(Options{Auth: sessions})
			token, s, _ := sessions.Login(context.Background(), b.password, "peer")
			for _, item := range []struct{ method, path string }{{"GET", "/api/v1/status"}, {"GET", "/api/v1/host/hardware"}, {"GET", "/api/v1/containers/" + strings.Repeat("a", 64) + "/info"}, {"GET", "/api/v1/backups/file"}, {"GET", "/api/v1/console/ws"}, {"POST", "/api/v1/console/ticket"}, {"GET", "/api/v1/ssh/keys"}, {"POST", "/api/v1/ssh/keys/generate"}, {"GET", "/api/v1/logs"}, {"GET", "/api/v1/logs/download"}, {"POST", "/api/v1/install/full"}} {
				r := httptest.NewRequest(item.method, "https://127.0.0.1:81"+item.path, strings.NewReader("{}"))
				r.AddCookie(&http.Cookie{Name: sessionCookie, Value: token})
				r.Header.Set("Content-Type", "application/json")
				r.Header.Set("X-Jeehost-CSRF", s.CSRF)
				w := httptest.NewRecorder()
				h.ServeHTTP(w, r)
				if w.Code != 403 || !strings.Contains(w.Body.String(), "must_change_password") {
					t.Fatal("factory session bypass", item, w.Code)
				}
			}
		})
	}
}
func TestRecoveryHTTPRequiresOwningBrowserAndRootOnlyButton(t *testing.T) {
	b := &resetBackend{passwordBackend{password: "personal-password"}}
	sessions, _ := auth.New(b, "", "box", nil)
	defer sessions.Close()
	recovery := auth.NewRecovery(sessions, func() bool { return true })
	h, _ := New(Options{Auth: sessions, Recovery: recovery})
	call := func(path, body, csrf string, cookie *http.Cookie, local bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "https://127.0.0.1:81"+path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-Jeehost-Recovery", csrf)
		if cookie != nil {
			r.AddCookie(cookie)
		}
		if local {
			r = r.WithContext(context.WithValue(r.Context(), http.LocalAddrContextKey, &net.UnixAddr{Name: "control.sock", Net: "unix"}))
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	w := call("/api/v1/auth/recovery/start", "{}", "", nil, false)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	cookie := w.Result().Cookies()[0]
	if cookie.Name != recoveryCookie || !cookie.Secure || !cookie.HttpOnly || cookie.SameSite != http.SameSiteStrictMode {
		t.Fatal("unsafe recovery cookie")
	}
	var status auth.RecoveryStatus
	json.Unmarshal(w.Body.Bytes(), &status)
	if cookie.Expires.Before(status.Expires.Add(auth.RecoveryGrantLifetime - time.Second)) {
		t.Fatal("recovery cookie expires before a late physical grant can finish")
	}
	duplicate := httptest.NewRequest("GET", "https://127.0.0.1:81/api/v1/auth/recovery/status", nil)
	duplicate.Header.Set("Cookie", recoveryCookie+"=; "+recoveryCookie+"="+cookie.Value)
	duplicateResult := httptest.NewRecorder()
	h.ServeHTTP(duplicateResult, duplicate)
	if duplicateResult.Code != 403 {
		t.Fatal("duplicate recovery cookie accepted")
	}
	if w = call("/api/v1/auth/recovery/button", `{"action":"pressed","seen":0}`, "", cookie, false); w.Code != 401 {
		t.Fatal("remote button accepted", w.Code)
	}
	for _, action := range []string{"pressed", "released"} {
		if w = call("/api/v1/auth/recovery/button", `{"action":"`+action+`","seen":0}`, "", nil, true); w.Code != 200 || !strings.Contains(w.Body.String(), "true") {
			t.Fatal("local button rejected", w.Code, w.Body)
		}
	}
	if w = call("/api/v1/auth/recovery/finish", "{}", status.CSRF, nil, false); w.Code != 403 {
		t.Fatal("foreign browser got password", w.Code)
	}
	if w = call("/api/v1/auth/recovery/finish", "{}", "", cookie, false); w.Code != 403 {
		t.Fatal("missing recovery CSRF", w.Code)
	}
	w = call("/api/v1/auth/recovery/finish", "{}", status.CSRF, cookie, false)
	var result struct {
		Password string `json:"password"`
	}
	json.Unmarshal(w.Body.Bytes(), &result)
	if w.Code != 200 || len(result.Password) != 17 || b.password != result.Password {
		t.Fatal("reset result invalid", w.Code)
	}
	if w = call("/api/v1/auth/recovery/finish", "{}", status.CSRF, cookie, false); w.Code != 403 || strings.Contains(w.Body.String(), result.Password) {
		t.Fatal("password disclosed twice")
	}
	// Authenticated remote callers also cannot synthesize a physical event.
	token, s, _ := sessions.Login(context.Background(), result.Password, "peer")
	r := httptest.NewRequest("POST", "https://127.0.0.1:81/api/v1/auth/recovery/button", strings.NewReader(`{"action":"pressed","seen":0}`))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-Jeehost-CSRF", s.CSRF)
	r.AddCookie(&http.Cookie{Name: sessionCookie, Value: token})
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatal("session faked physical presence")
	}
}
func TestSSHKeysRequireSessionCSRFAndFreshPassword(t *testing.T) {
	b := &passwordBackend{password: "personal-password"}
	sessions, _ := auth.New(b, "", "box", nil)
	defer sessions.Close()
	keys := &sshkeys.Manager{Home: t.TempDir(), LockPath: filepath.Join(t.TempDir(), "keys.lock")}
	h, _ := New(Options{Auth: sessions, SSHKeys: keys})
	token, s, _ := sessions.Login(context.Background(), b.password, "peer")
	for _, tc := range []struct {
		password, csrf string
		status         int
	}{{b.password, "", 403}, {"wrong", s.CSRF, 401}, {b.password, s.CSRF, 200}} {
		body, _ := json.Marshal(map[string]string{"current": tc.password, "name": "PC", "passphrase": ""})
		r := httptest.NewRequest("POST", "https://127.0.0.1:81/api/v1/ssh/keys/generate", strings.NewReader(string(body)))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-Jeehost-CSRF", tc.csrf)
		r.AddCookie(&http.Cookie{Name: sessionCookie, Value: token})
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != tc.status {
			t.Fatal(w.Code, w.Body)
		}
		if w.Code == 200 && !strings.Contains(w.Body.String(), "OPENSSH PRIVATE KEY") {
			t.Fatal("one-use private download missing")
		}
	}
	list, _ := keys.List()
	if len(list) != 1 {
		t.Fatal("unauthorized key was installed")
	}
	r := httptest.NewRequest("GET", "https://127.0.0.1:81/api/v1/ssh/keys", nil)
	r.AddCookie(&http.Cookie{Name: sessionCookie, Value: token})
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 200 || strings.Contains(w.Body.String(), "PRIVATE KEY") {
		t.Fatal("list exposes private key")
	}
}

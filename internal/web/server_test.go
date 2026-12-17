package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeedom/jeehost/internal/config"
	"github.com/jeedom/jeehost/internal/host"
	"github.com/jeedom/jeehost/internal/lock"
	"github.com/jeedom/jeehost/internal/tasks"
)

func TestOnlyBusyRefusalsAllowActionRetry(t *testing.T) {
	for _, test := range []struct {
		status  int
		message string
		code    string
	}{
		{http.StatusConflict, lock.ErrBusy.Error(), "operation_busy"},
		{http.StatusConflict, "changement réseau en attente", ""},
		{http.StatusForbidden, lock.ErrBusy.Error(), ""},
	} {
		w := httptest.NewRecorder()
		fail(w, test.status, test.message)
		var body map[string]string
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		if w.Code != test.status || body["error"] != test.message || body["code"] != test.code {
			t.Fatal(w.Code, body)
		}
	}
}

func TestRequestBoundaryAndIndependentTask(t *testing.T) {
	d := t.TempDir()
	m := tasks.New(filepath.Join(d, "s"), filepath.Join(d, "r"))
	serviceCtx, cancelService := context.WithCancel(context.Background())
	defer cancelService()
	workStarted := make(chan struct{})
	finish := make(chan struct{})
	if err := os.MkdirAll(filepath.Join(d, "run/systemd/system"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(d, "etc"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(d, "etc/hosts"), []byte("127.0.0.1 localhost\n"), 0644); err != nil {
		t.Fatal(err)
	}
	control := &host.Controller{Root: d, Run: func(ctx context.Context, name string, args ...string) ([]byte, error) {
		if args[len(args)-1] == "status" {
			return []byte("old\n"), nil
		}
		close(workStarted)
		<-finish
		return nil, ctx.Err()
	}}
	h, err := newTestHandler(t, Options{Context: serviceCtx, Tasks: m, Host: control, Snapshot: func() Status { return Status{Config: config.Default()} }})
	if err != nil {
		t.Fatal(err)
	}
	call := func(method, path, body string, headers map[string]string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "http://127.0.0.1:81"+path, strings.NewReader(body))
		for k, v := range headers {
			r.Header.Set(k, v)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	w := call("GET", "/api/v1/session", "", nil)
	var session struct {
		Token string `json:"csrf_token"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &session); err != nil || session.Token == "" {
		t.Fatal("token missing", err)
	}
	for _, test := range []struct {
		name, method, path, body string
		headers                  map[string]string
		code                     int
	}{
		{"csrf", "POST", "/api/v1/host/hostname", `{"hostname":"jeedom"}`, nil, 403},
		{"retention without csrf", "POST", "/api/v1/logs/retention", `{"hours":36,"max_mib":137}`, nil, 403},
		{"foreign origin", "POST", "/api/v1/host/hostname", `{"hostname":"jeedom"}`, map[string]string{"Origin": "http://evil.example", "X-Jeehost-CSRF": session.Token}, 403},
		{"foreign fetch", "GET", "/api/v1/status", "", map[string]string{"Sec-Fetch-Site": "cross-site"}, 403},
		{"get mutation", "GET", "/api/v1/host/hostname", "", nil, 404},
		{"unknown input", "POST", "/api/v1/host/hostname", `{"command":"rm"}`, map[string]string{"Content-Type": "application/json", "X-Jeehost-CSRF": session.Token}, 400},
		{"extra json", "POST", "/api/v1/host/hostname", `{"hostname":"jeedom"} {}`, map[string]string{"Content-Type": "application/json", "X-Jeehost-CSRF": session.Token}, 400},
		{"missing content type", "POST", "/api/v1/host/hostname", `{"hostname":"jeedom"}`, map[string]string{"X-Jeehost-CSRF": session.Token}, 415},
		{"removed diagnostic", "POST", "/api/v1/tasks/diagnostic", "{}", map[string]string{"Content-Type": "application/json", "X-Jeehost-CSRF": session.Token}, 405},
	} {
		t.Run(test.name, func(t *testing.T) {
			w := call(test.method, test.path, test.body, test.headers)
			if w.Code != test.code {
				t.Fatalf("got %d want %d: %s", w.Code, test.code, w.Body)
			}
		})
	}
	r := httptest.NewRequest("GET", "http://attacker.example/api/v1/session", nil)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatal("DNS rebinding host accepted")
	}
	r = httptest.NewRequest("POST", "http://127.0.0.1:81/api/v1/host/hostname", strings.NewReader(`{"hostname":"jeedom"}`))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-Jeehost-CSRF", session.Token)
	r.Header.Set("Origin", "http://127.0.0.1:81")
	requestCtx, cancelRequest := context.WithCancel(context.Background())
	r = r.WithContext(requestCtx)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 202 {
		t.Fatal(w.Code, w.Body)
	}
	<-workStarted
	cancelRequest()
	w = call("POST", "/api/v1/host/hostname", `{"hostname":"jeedom"}`, map[string]string{"Content-Type": "application/json", "X-Jeehost-CSRF": session.Token})
	if w.Code != 409 {
		t.Fatal("double submission accepted", w.Code)
	}
	var refusal map[string]string
	if err := json.Unmarshal(w.Body.Bytes(), &refusal); err != nil || refusal["code"] != "operation_busy" {
		t.Fatal("busy refusal cannot be retried", refusal, err)
	}
	close(finish)
	m.Wait()
	list, err := m.List()
	if err != nil || len(list) != 1 || list[0].Status != "succeeded" {
		t.Fatalf("browser canceled durable task: %+v %v", list, err)
	}
	for _, path := range []string{"/", "/app.js", "/style.css", "/theme.js", "/jeedom-logo.png", "/jeedom-symbol.png", "/api/v1/status", "/api/v1/health"} {
		w = call("GET", path, "", nil)
		if w.Code != http.StatusOK || w.Header().Get("Content-Security-Policy") == "" {
			t.Fatal(path, w.Code)
		}
	}
}

func TestObservationRejectsPersistentActions(t *testing.T) {
	h, err := newTestHandler(t, Options{Context: context.Background(), Host: &host.Controller{}, Snapshot: func() Status { return Status{Observation: true} }, Tasks: tasks.New(t.TempDir(), t.TempDir())})
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("GET", "http://localhost/api/v1/session", nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	var session struct {
		Token string `json:"csrf_token"`
	}
	json.Unmarshal(w.Body.Bytes(), &session)
	r = httptest.NewRequest("POST", "http://localhost/api/v1/host/hostname", strings.NewReader(`{"hostname":"jeedom"}`))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-Jeehost-CSRF", session.Token)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 409 {
		t.Fatal(w.Code)
	}
}

func TestStatusIdentifiesIncompleteTaskSnapshots(t *testing.T) {
	m := tasks.New(t.TempDir(), t.TempDir())
	h, err := newTestHandler(t, Options{Context: context.Background(), Tasks: m, Snapshot: func() Status { return Status{} }})
	if err != nil {
		t.Fatal(err)
	}
	readStatus := func() Status {
		t.Helper()
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", "http://localhost/api/v1/status", nil))
		var s Status
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &s) != nil {
			t.Fatal(w.Code, w.Body)
		}
		return s
	}
	if s := readStatus(); len(s.Tasks) != 0 || s.TasksTruncated {
		t.Fatal(s)
	}
	// Partial records must not masquerade as a complete, healthy history.
	corrupt := filepath.Join(m.Dir, "corrupt.json")
	if err := os.MkdirAll(m.Dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(corrupt, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if s := readStatus(); !s.TasksTruncated || !s.Observation || len(s.Warnings) == 0 {
		t.Fatal(s)
	}
	if err := os.Remove(corrupt); err != nil {
		t.Fatal(err)
	}
	for n := 1; n <= 101; n++ {
		if _, err := m.Run(context.Background(), "diagnostic", func(context.Context, *tasks.Progress) error { return nil }); err != nil {
			t.Fatal(err)
		}
		if n >= 100 {
			if s := readStatus(); len(s.Tasks) != 100 || s.TasksTruncated != (n > 100) {
				t.Fatalf("history of %d tasks: %+v", n, s)
			}
		}
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "http://localhost/api/v1/tasks", nil))
	var history []tasks.Task
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &history) != nil || len(history) != 101 {
		t.Fatal("full history was truncated", w.Code, w.Body)
	}
}

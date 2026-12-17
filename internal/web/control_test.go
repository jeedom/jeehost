package web

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeedom/jeehost/internal/deploy"
	"github.com/jeedom/jeehost/internal/tasks"
)

func TestInstanceActionsAreProtectedExclusiveAndDetachedFromBrowser(t *testing.T) {
	root := t.TempDir()
	m := tasks.New(filepath.Join(root, "state"), filepath.Join(root, "run"))
	d := deploy.New(m, "")
	entered, finish := make(chan error, 1), make(chan struct{})
	d.StartDocker = func(ctx context.Context) error { entered <- ctx.Err(); <-finish; return nil }
	h, err := newTestHandler(t, Options{Context: context.Background(), Tasks: m, Installation: d, Snapshot: func() Status { return Status{Installation: deploy.Report{Enabled: true}} }})
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "http://localhost/api/v1/session", nil))
	var session struct {
		Token string `json:"csrf_token"`
	}
	json.Unmarshal(w.Body.Bytes(), &session)
	call := func(method, action, body, token string) *httptest.ResponseRecorder {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		r := httptest.NewRequest(method, "http://localhost/api/v1/instance/"+action, strings.NewReader(body)).WithContext(ctx)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-Jeehost-CSRF", token)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	if w = call("POST", "stop", "{}", ""); w.Code != 403 {
		t.Fatal(w.Code)
	}
	for _, tc := range []struct{ action, body string }{{"mode", `{"mode":"invalid"}`}, {"stop", `{"mode":"auto"}`}, {"shell", `{}`}, {"start", `{"command":"true"}`}} {
		if w = call("POST", tc.action, tc.body, session.Token); w.Code != 400 {
			t.Fatal(tc, w.Code)
		}
	}
	if w = call("GET", "stop", "{}", ""); w.Code != 404 {
		t.Fatal(w.Code)
	}
	if w = call("POST", "docker-start", "{}", session.Token); w.Code != 202 {
		t.Fatal(w.Code, w.Body)
	}
	if err = <-entered; err != nil {
		t.Fatal("browser cancellation propagated", err)
	}
	w = call("POST", "docker-start", "{}", session.Token)
	close(finish)
	m.Wait()
	if w.Code != 409 {
		t.Fatal("duplicate action not blocked", w.Code)
	}
	items, err := m.List()
	if err != nil || len(items) != 1 || items[0].Status != "succeeded" {
		t.Fatal(items, err)
	}
}

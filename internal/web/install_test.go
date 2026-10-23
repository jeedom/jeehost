package web

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeedom/jeego/internal/deploy"
	"github.com/jeedom/jeego/internal/tasks"
)

func TestInstallationUsesServiceContextAndProtectedRoute(t *testing.T) {
	root := t.TempDir()
	m := tasks.New(filepath.Join(root, "state"), filepath.Join(root, "run"))
	installer := deploy.New(m, "")
	installer.SettingsPath = filepath.Join(root, "jeedom.json")
	installer.StatePath = filepath.Join(root, "deployment.json")
	got := make(chan error, 1)
	installer.EnsureDocker = func(ctx context.Context, step func(string) error) error {
		got <- ctx.Err()
		return errors.New("fixture stopped before Docker")
	}
	h, e := newTestHandler(t, Options{Context: context.Background(), Snapshot: func() Status { return Status{Installation: deploy.Report{Enabled: true}} }, Tasks: m, Installation: installer})
	if e != nil {
		t.Fatal(e)
	}
	session := httptest.NewRecorder()
	h.ServeHTTP(session, httptest.NewRequest("GET", "http://localhost/api/v1/session", nil))
	var s struct {
		Token string `json:"csrf_token"`
	}
	json.Unmarshal(session.Body.Bytes(), &s)
	call := func(body, token string) *httptest.ResponseRecorder {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		r := httptest.NewRequest("POST", "http://localhost/api/v1/install/full", strings.NewReader(body)).WithContext(ctx)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-Jeego-CSRF", token)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	if w := call("{}", ""); w.Code != 403 {
		t.Fatal(w.Code)
	}
	if w := call(`{"image":"arbitrary"}`, s.Token); w.Code != 400 {
		t.Fatal(w.Code)
	}
	if w := call("{}", s.Token); w.Code != 202 {
		t.Fatal(w.Code, w.Body)
	}
	if e := <-got; e != nil {
		t.Fatal("browser cancellation propagated", e)
	}
	m.Wait()
	items, e := m.List()
	if e != nil || len(items) != 1 || items[0].Status != "failed" {
		t.Fatal(items, e)
	}
}

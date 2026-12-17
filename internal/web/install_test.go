package web

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeedom/jeehost/internal/deploy"
	"github.com/jeedom/jeehost/internal/docker"
	"github.com/jeedom/jeehost/internal/tasks"
)

func TestInstallationUsesServiceContextAndProtectedRoute(t *testing.T) {
	root := t.TempDir()
	m := tasks.New(filepath.Join(root, "state"), filepath.Join(root, "run"))
	installer := deploy.New(m, "")
	installer.SettingsPath = filepath.Join(root, "jeedom.json")
	installer.StatePath = filepath.Join(root, "deployment.json")
	got := make(chan error, 1)
	installer.Engine = func() (deploy.Engine, error) {
		return installProbe{got: got}, nil
	}
	installer.EnsureDocker = func(context.Context, func(string) error) error {
		t.Error("Jeedom installation must not install Docker")
		return nil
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
		r.Header.Set("X-Jeehost-CSRF", token)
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

type installProbe struct {
	deploy.Engine
	got chan error
}

func (p installProbe) Negotiate(ctx context.Context) (docker.Version, error) {
	p.got <- ctx.Err()
	return docker.Version{}, errors.New("fixture stopped before Docker")
}
func (installProbe) Close() {}

func TestDockerInstallRouteIsProtectedExclusiveAndIndependent(t *testing.T) {
	root := t.TempDir()
	m := tasks.New(filepath.Join(root, "state"), filepath.Join(root, "run"))
	installer := deploy.New(m, "")
	entered, finish := make(chan error, 1), make(chan struct{})
	installer.EnsureDocker = func(ctx context.Context, step func(string) error) error {
		entered <- ctx.Err()
		<-finish
		return step("Docker accessible")
	}
	installer.Engine = func() (deploy.Engine, error) {
		t.Error("Docker installation must not create Jeedom resources")
		return nil, errors.New("unexpected Jeedom engine access")
	}
	observation := false
	h, err := newTestHandler(t, Options{Context: context.Background(), Tasks: m, Installation: installer, Snapshot: func() Status {
		return Status{Observation: observation, Installation: deploy.Report{Enabled: true}}
	}})
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "http://localhost/api/v1/session", nil))
	var session struct {
		Token string `json:"csrf_token"`
	}
	json.Unmarshal(w.Body.Bytes(), &session)
	call := func(body, token string) *httptest.ResponseRecorder {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		r := httptest.NewRequest("POST", "http://localhost/api/v1/docker/install", strings.NewReader(body)).WithContext(ctx)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-Jeehost-CSRF", token)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	if w = call("{}", ""); w.Code != 403 {
		t.Fatal(w.Code)
	}
	if w = call(`{"command":"arbitrary"}`, session.Token); w.Code != 400 {
		t.Fatal(w.Code)
	}
	observation = true
	if w = call("{}", session.Token); w.Code != 409 {
		t.Fatal(w.Code)
	}
	observation = false
	if w = call("{}", session.Token); w.Code != 202 {
		t.Fatal(w.Code, w.Body)
	}
	if err = <-entered; err != nil {
		t.Fatal("browser cancellation propagated", err)
	}
	w = call("{}", session.Token)
	close(finish)
	m.Wait()
	if w.Code != 409 {
		t.Fatal("duplicate Docker installation accepted", w.Code)
	}
	items, err := m.List()
	if err != nil || len(items) != 1 || items[0].Kind != "docker-install" || items[0].Status != "succeeded" {
		t.Fatal(items, err)
	}
}

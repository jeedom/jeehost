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

type resetGate struct {
	deploy.Engine
	entered chan error
	finish  chan struct{}
}

func (e *resetGate) Close() {}
func (e *resetGate) Negotiate(ctx context.Context) (docker.Version, error) {
	e.entered <- ctx.Err()
	<-e.finish
	return docker.Version{}, errors.New("test engine unavailable")
}

func TestResetHTTPConfirmationCSRFExclusivityAndBrowserDisconnect(t *testing.T) {
	root := t.TempDir()
	m := tasks.New(filepath.Join(root, "state"), filepath.Join(root, "run"))
	d := deploy.New(m, "")
	s := deploy.State{SchemaVersion: 1, ID: strings.Repeat("a", 32), Settings: deploy.DefaultSettings(), Phase: "ready", PinnedImage: "ghcr.io/jeedom/core@sha256:" + strings.Repeat("b", 64), ImageID: "sha256:" + strings.Repeat("c", 64), ContainerID: strings.Repeat("d", 64), Mode: "auto", Desired: "running"}
	if err := deploy.SaveState(d.StatePath, s); err != nil {
		t.Fatal(err)
	}
	e := &resetGate{entered: make(chan error, 1), finish: make(chan struct{})}
	d.Engine = func() (deploy.Engine, error) { return e, nil }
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
	call := func(method, body, token string) *httptest.ResponseRecorder {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		r := httptest.NewRequest(method, "http://localhost/api/v1/reset", strings.NewReader(body)).WithContext(ctx)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-Jeehost-CSRF", token)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	valid := `{"confirm":"RESET","instance_id":"` + s.ID + `"}`
	if w = call("POST", valid, ""); w.Code != 403 {
		t.Fatal(w.Code)
	}
	if w = call("GET", valid, ""); w.Code != 404 {
		t.Fatal(w.Code)
	}
	for _, body := range []string{`{}`, `{"confirm":true}`, `{"confirm":"reset","instance_id":"x"}`, `{"confirm":"RESET"}`, `{"confirm":"RESET","resume":true,"instance_id":"x"}`, `{"confirm":"RESET","instance_id":"x","command":"rm"}`} {
		if w = call("POST", body, session.Token); w.Code != 400 {
			t.Fatal(body, w.Code)
		}
	}
	if w = call("POST", valid, session.Token); w.Code != 202 {
		t.Fatal(w.Code, w.Body)
	}
	if err = <-e.entered; err != nil {
		t.Fatal("browser cancellation propagated", err)
	}
	w = call("POST", valid, session.Token)
	close(e.finish)
	m.Wait()
	if w.Code != 409 {
		t.Fatal("concurrent reset accepted", w.Code)
	}
	items, err := m.List()
	if err != nil || len(items) != 1 || items[0].Status != "failed" {
		t.Fatal(items, err)
	}
}

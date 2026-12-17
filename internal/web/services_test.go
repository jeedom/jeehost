package web

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeedom/jeehost/internal/deploy"
	"github.com/jeedom/jeehost/internal/tasks"
)

func registerMQTTTestService(t *testing.T, d *deploy.Manager) {
	t.Helper()
	manifest, err := os.ReadFile("../deploy/testdata/mqtt2-mosquitto.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := d.RegisterPluginService("mqtt2", "mosquitto", manifest); err != nil {
		t.Fatal(err)
	}
}

func TestServiceCommandsRequireCSRFAndHaveFixedScope(t *testing.T) {
	root := t.TempDir()
	m := tasks.New(filepath.Join(root, "state"), filepath.Join(root, "run"))
	d := deploy.New(m, "disabled test deployment")
	registerMQTTTestService(t, d)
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
	for _, tc := range []struct {
		method, path, body, token string
		code                      int
	}{
		{"POST", "mosquitto/start", "{}", "", 403},
		{"GET", "mosquitto/stop", "{}", "", 404},
		{"POST", "other/start", "{}", session.Token, 404},
		{"POST", "mosquitto/shell", "{}", session.Token, 400},
		{"POST", "mosquitto/start", `{"image":"other"}`, session.Token, 400},
		{"POST", "mosquitto/remove", "{}", session.Token, 400},
		{"POST", "mosquitto/update", "{}", session.Token, 400},
		{"POST", "mosquitto/recreate", "{}", session.Token, 400},
	} {
		r := httptest.NewRequest(tc.method, "http://localhost/api/v1/services/"+tc.path, strings.NewReader(tc.body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-Jeehost-CSRF", tc.token)
		w = httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != tc.code {
			t.Fatal(tc, w.Code, w.Body)
		}
	}
	items, err := m.List()
	if err != nil || len(items) != 0 {
		t.Fatal("invalid requests launched a task", items, err)
	}
}

// The service watchdog probes /status with a short deadline. A slow or absent
// Docker engine must not turn that read-only HTTP probe into a failed watchdog.
func TestStatusServesCachedServiceObservationWithoutCallingDocker(t *testing.T) {
	root := t.TempDir()
	m := tasks.New(filepath.Join(root, "state"), filepath.Join(root, "run"))
	d := deploy.New(m, "")
	d.Engine = func() (deploy.Engine, error) { t.Fatal("status synchronously contacted Docker"); return nil, nil }
	h, err := newTestHandler(t, Options{Tasks: m, Installation: d, Snapshot: func() Status {
		return Status{Services: []deploy.ServiceStatus{{Name: "Mosquitto", Status: "unavailable"}}}
	}})
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "http://localhost/api/v1/status", nil))
	var result Status
	if err = json.Unmarshal(w.Body.Bytes(), &result); err != nil || w.Code != 200 || len(result.Services) != 1 || result.Services[0].Status != "unavailable" {
		t.Fatal(w.Code, w.Body, err)
	}
}

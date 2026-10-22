package web

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeedom/jeego/internal/deploy"
	"github.com/jeedom/jeego/internal/tasks"
)

func TestServiceCommandsRequireCSRFAndHaveFixedScope(t *testing.T) {
	root := t.TempDir()
	m := tasks.New(filepath.Join(root, "state"), filepath.Join(root, "run"))
	d := deploy.New(m, "disabled test deployment")
	h, err := New(Options{Context: context.Background(), Tasks: m, Installation: d, Snapshot: func() Status { return Status{Installation: deploy.Report{Enabled: true}} }})
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "http://localhost/api/v1/session", nil))
	var session map[string]string
	json.Unmarshal(w.Body.Bytes(), &session)
	for _, tc := range []struct {
		method, path, body, token string
		code                      int
	}{
		{"POST", "mosquitto/start", "{}", "", 403},
		{"GET", "mosquitto/stop", "{}", "", 404},
		{"POST", "other/start", "{}", session["csrf_token"], 405},
		{"POST", "mosquitto/shell", "{}", session["csrf_token"], 400},
		{"POST", "mosquitto/start", `{"image":"other"}`, session["csrf_token"], 400},
		{"POST", "mosquitto/remove", "{}", session["csrf_token"], 400},
		{"POST", "mosquitto/update", "{}", session["csrf_token"], 400},
		{"POST", "mosquitto/recreate", "{}", session["csrf_token"], 400},
	} {
		r := httptest.NewRequest(tc.method, "http://localhost/api/v1/services/"+tc.path, strings.NewReader(tc.body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-Jeego-CSRF", tc.token)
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

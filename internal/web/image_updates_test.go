package web

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeedom/jeehost/internal/deploy"
	"github.com/jeedom/jeehost/internal/lock"
	"github.com/jeedom/jeehost/internal/tasks"
)

func TestImageUpdateSettingsAndGlobalChecksRequireCSRFAndTaskLock(t *testing.T) {
	root := t.TempDir()
	m := tasks.New(filepath.Join(root, "state"), filepath.Join(root, "run"))
	d := deploy.New(m, "")
	observing := false
	h, err := newTestHandler(t, Options{Context: context.Background(), Tasks: m, Installation: d, Snapshot: func() Status { return Status{Observation: observing, Installation: deploy.Report{Enabled: true}} }})
	if err != nil {
		t.Fatal(err)
	}
	response := httptest.NewRecorder()
	h.ServeHTTP(response, httptest.NewRequest("GET", "http://localhost/api/v1/session", nil))
	var session struct {
		Token string `json:"csrf_token"`
	}
	if json.Unmarshal(response.Body.Bytes(), &session) != nil || session.Token == "" {
		t.Fatal(response.Body)
	}
	call := func(path, body, token string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "http://localhost/api/v1/images/"+path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-Jeehost-CSRF", token)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	policy := `{"target":"jeedom","enabled":true,"time":"03:00","stable_hours":48}`
	for _, path := range []string{"check", "automatic"} {
		body := "{}"
		if path == "automatic" {
			body = policy
		}
		if w := call(path, body, ""); w.Code != 403 {
			t.Fatal(path, w.Code, w.Body)
		}
		if w := call(path, `{"shell":"unexpected"}`, session.Token); w.Code != 400 {
			t.Fatal(path, w.Code, w.Body)
		}
		observing = true
		if w := call(path, body, session.Token); w.Code != 409 {
			t.Fatal(path, w.Code, w.Body)
		}
		observing = false
		l, err := lock.Acquire(m.LockPath)
		if err != nil {
			t.Fatal(err)
		}
		w := call(path, body, session.Token)
		l.Close()
		if w.Code != 409 || !strings.Contains(w.Body.String(), "operation_busy") {
			t.Fatal(path, w.Code, w.Body)
		}
	}
	for _, body := range []string{`{"target":"jeedom","enabled":true,"time":"99:00","stable_hours":48}`, `{"target":"jeedom","enabled":true,"time":"03:00","stable_hours":-1}`, `{"target":"jeedom","enabled":true,"time":"03:00","stable_hours":9000}`} {
		if w := call("automatic", body, session.Token); w.Code != 400 {
			t.Fatal(w.Code, w.Body)
		}
	}
	if list, err := m.List(); err != nil || len(list) != 0 {
		t.Fatal("refused requests created tasks", list, err)
	}
}

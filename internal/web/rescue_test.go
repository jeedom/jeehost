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

func TestRescueRequiresCSRFConfirmationAndTaskLock(t *testing.T) {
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
	call := func(method, body, token string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "http://localhost/api/v1/jeedom/rescue", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-Jeehost-CSRF", token)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}

	valid := `{"action":"cache","confirm":"cache","instance_id":"` + strings.Repeat("a", 32) + `","container_id":"` + strings.Repeat("c", 64) + `"}`
	if w := call("GET", "", ""); w.Code != 200 || strings.TrimSpace(w.Body.String()) != "null" {
		t.Fatal(w.Code, w.Body)
	}
	if w := call("POST", valid, ""); w.Code != 403 {
		t.Fatal(w.Code, w.Body)
	}
	for _, invalid := range []string{
		strings.Replace(valid, `"confirm":"cache"`, `"confirm":""`, 1),
		strings.ReplaceAll(valid, "cache", "restore"),
		strings.ReplaceAll(valid, "cache", "other"),
		strings.Replace(valid, "{", `{"command":"shell",`, 1),
	} {
		if w := call("POST", invalid, session.Token); w.Code != 400 {
			t.Fatal(w.Code, w.Body)
		}
	}
	observing = true
	if w := call("POST", valid, session.Token); w.Code != 409 {
		t.Fatal(w.Code, w.Body)
	}
	observing = false
	l, err := lock.Acquire(m.LockPath)
	if err != nil {
		t.Fatal(err)
	}
	w := call("POST", valid, session.Token)
	l.Close()
	if w.Code != 409 || !strings.Contains(w.Body.String(), "operation_busy") {
		t.Fatal(w.Code, w.Body)
	}
	w = call("POST", valid, session.Token)
	m.Wait()
	if w.Code != 202 || !strings.Contains(w.Body.String(), "jeedom-rescue-cache") {
		t.Fatal(w.Code, w.Body)
	}
}

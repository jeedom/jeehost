package web

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeedom/jeego/internal/host"
	"github.com/jeedom/jeego/internal/tasks"
)

func TestHostActionsBoundaryAndSharedLock(t *testing.T) {
	root := t.TempDir()
	m := tasks.New(filepath.Join(root, "state"), filepath.Join(root, "run"))
	os.MkdirAll(filepath.Join(root, "run/systemd/system"), 0755)
	observation := false
	entered, finish := make(chan struct{}), make(chan struct{})
	control := &host.Controller{Root: root, Run: func(ctx context.Context, n string, a ...string) ([]byte, error) {
		if n == "systemd-run" {
			if ctx.Err() != nil {
				t.Error("browser context used")
			}
			close(entered)
			<-finish
		}
		return nil, nil
	}}
	h, err := New(Options{Context: context.Background(), Tasks: m, Host: control, Snapshot: func() Status { return Status{Observation: observation} }})
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "http://localhost/api/v1/session", nil))
	var session map[string]string
	json.Unmarshal(w.Body.Bytes(), &session)
	call := func(path, body, token string) *httptest.ResponseRecorder {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		r := httptest.NewRequest("POST", "http://localhost/api/v1/host/"+path, strings.NewReader(body)).WithContext(ctx)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-Jeego-CSRF", token)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	token := session["csrf_token"]
	for _, test := range []struct {
		path, body, token string
		code              int
	}{
		{"power", `{"action":"reboot","confirm":true}`, "", 403},
		{"power", `{"action":"reboot"}`, token, 400},
		{"power", `{"action":"shell","confirm":true}`, token, 400},
		{"power", `{"action":"poweroff","confirm":true,"command":"x"}`, token, 400},
		{"time", `{"timezone":"UTC","servers":["x\nNTP=bad"]}`, token, 400},
		{"time/sync", `{"command":"x"}`, token, 400},
	} {
		if w := call(test.path, test.body, test.token); w.Code != test.code {
			t.Fatal(test.path, w.Code, w.Body)
		}
	}
	observation = true
	if w = call("power", `{"action":"reboot","confirm":true}`, token); w.Code != 409 {
		t.Fatal(w.Code, w.Body)
	}
	observation = false
	if w = call("power", `{"action":"reboot","confirm":true}`, token); w.Code != 202 {
		t.Fatal(w.Code, w.Body)
	}
	<-entered
	if w = call("time/sync", `{}`, token); w.Code != 409 {
		t.Fatal("concurrent sync accepted", w.Code)
	}
	close(finish)
	m.Wait()
	if w = call("time/sync", `{}`, token); w.Code != 409 {
		t.Fatal("work allowed during pending reboot", w.Code)
	}
	w = httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "http://localhost/api/v1/status", nil))
	if !strings.Contains(w.Body.String(), `"action":"reboot"`) {
		t.Fatal(w.Body)
	}
}

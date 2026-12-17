package web

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeedom/jeehost/internal/eeprom"
	"github.com/jeedom/jeehost/internal/host"
	"github.com/jeedom/jeehost/internal/lock"
	"github.com/jeedom/jeehost/internal/tasks"
)

func TestEEPROMRoutesUseWebProtectionsAndCommonTaskLock(t *testing.T) {
	root := t.TempDir()
	taskManager := tasks.New(filepath.Join(root, "state"), filepath.Join(root, "run"))
	manager := eeprom.New(taskManager)
	manager.Root = root
	path := filepath.Join(root, "sys/firmware/devicetree/base")
	os.MkdirAll(path, 0755)
	os.WriteFile(filepath.Join(path, "model"), []byte("Raspberry Pi 5 Model B Rev 1.0\x00"), 0600)
	os.WriteFile(filepath.Join(path, "compatible"), []byte("raspberrypi,5-model-b\x00"), 0600)
	calls := 0
	manager.Run = func(context.Context, string, ...string) ([]byte, error) {
		calls++
		t.Fatal("status route executed command")
		return nil, nil
	}
	observation := false
	h, err := newTestHandler(t, Options{Context: context.Background(), Tasks: taskManager, Host: &host.Controller{}, EEPROM: manager, Snapshot: func() Status { return Status{Observation: observation} }})
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "http://localhost/api/v1/session", nil))
	var session struct {
		Token string `json:"csrf_token"`
	}
	json.Unmarshal(w.Body.Bytes(), &session)
	call := func(method, path, body, token string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "http://localhost"+path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-Jeehost-CSRF", token)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	for _, test := range []struct {
		action, body, token string
		code                int
	}{{"check", "{}", "", 403}, {"update", "{}", session.Token, 400}, {"check", `{"command":"shell"}`, session.Token, 400}, {"flash", "{}", session.Token, 400}} {
		if w := call("POST", "/api/v1/host/eeprom/"+test.action, test.body, test.token); w.Code != test.code {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	l, err := lock.Acquire(taskManager.LockPath)
	if err != nil {
		t.Fatal(err)
	}
	if w := call("POST", "/api/v1/host/eeprom/check", "{}", session.Token); w.Code != 409 || !strings.Contains(w.Body.String(), "operation_busy") {
		t.Fatal(w.Code, w.Body.String())
	}
	l.Close()
	observation = true
	if w := call("POST", "/api/v1/host/eeprom/check", "{}", session.Token); w.Code != 409 {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := call("GET", "/api/v1/status", "", session.Token); w.Code != 200 || !strings.Contains(w.Body.String(), `"eeprom"`) {
		t.Fatal(w.Code, w.Body.String())
	}
	if calls != 0 {
		t.Fatal("status blocked on external command")
	}
	os.WriteFile(filepath.Join(path, "model"), []byte("generic ARM64"), 0600)
	if w := call("GET", "/api/v1/status", "", session.Token); strings.Contains(w.Body.String(), `"eeprom"`) {
		t.Fatal("function exposed on other hardware")
	}
}

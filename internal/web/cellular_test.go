package web

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeedom/jeehost/internal/cellular"
	"github.com/jeedom/jeehost/internal/config"
	"github.com/jeedom/jeehost/internal/network"
	"github.com/jeedom/jeehost/internal/tasks"
)

func TestCellularHTTPRequiresCSRFAndWritableState(t *testing.T) {
	root := t.TempDir()
	tm := tasks.New(filepath.Join(root, "state"), filepath.Join(root, "run"))
	m := cellular.New(tm)
	observation := false
	h, err := newTestHandler(t, Options{Context: context.Background(), Tasks: tm, Network: network.New(tm), Cellular: m, Snapshot: func() Status { return Status{Config: config.Default(), Observation: observation} }})
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "http://localhost/api/v1/session", nil))
	var session struct {
		Token string `json:"csrf_token"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &session); err != nil {
		t.Fatal(err)
	}
	call := func(body, token string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "http://localhost/api/v1/cellular/configure", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-Jeehost-CSRF", token)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	body := `{"modem":"/org/freedesktop/ModemManager1/Modem/0","primary":"eth0","apn":"orange","pin":"9876"}`
	if w := call(body, ""); w.Code != 403 {
		t.Fatal(w.Code)
	}
	observation = true
	if w := call(body, session.Token); w.Code != 409 {
		t.Fatal(w.Code, w.Body.String())
	}
	observation = false
	if w := call(`{"apn":"bad\nvalue","pin":"9876"}`, session.Token); w.Code != 400 || strings.Contains(w.Body.String(), "9876") {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := call(`{"package":"arbitrary"}`, session.Token); w.Code != 400 {
		t.Fatal(w.Code)
	}
}

package web

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeedom/jeehost/internal/deploy"
	"github.com/jeedom/jeehost/internal/tasks"
)

func TestExternalRoutesRejectUnconfirmedOrArbitrarySpecifications(t *testing.T) {
	root := t.TempDir()
	m := tasks.New(filepath.Join(root, "state"), filepath.Join(root, "run"))
	d := deploy.New(m, "")
	h, err := newTestHandler(t, Options{Context: context.Background(), Tasks: m, Installation: d, Snapshot: func() Status { return Status{Installation: deploy.Report{Enabled: true}} }})
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "http://localhost/api/v1/session", nil))
	var session struct {
		Token string `json:"csrf_token"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &session)
	for _, tc := range []struct {
		action, body string
		token        bool
		code         int
	}{
		{"start", `{}`, false, 403},
		{"shell", `{}`, true, 400},
		{"start", `{"target":"name","revision":"` + strings.Repeat("a", 64) + `"}`, true, 400},
		{"remove", `{"target":"` + strings.Repeat("a", 64) + `","revision":"` + strings.Repeat("b", 64) + `"}`, true, 400},
		{"recreate", `{"target":"` + strings.Repeat("a", 64) + `","revision":"` + strings.Repeat("b", 64) + `","confirm":true,"spec":{"Image":"other"}}`, true, 400},
	} {
		r := httptest.NewRequest("POST", "http://localhost/api/v1/docker-services/"+tc.action, strings.NewReader(tc.body))
		r.Header.Set("Content-Type", "application/json")
		if tc.token {
			r.Header.Set("X-Jeehost-CSRF", session.Token)
		}
		w = httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != tc.code {
			t.Fatal(tc, w.Code, w.Body.String())
		}
	}
	if items, err := m.List(); err != nil || len(items) != 0 {
		t.Fatal("invalid request launched work", items, err)
	}
}

package web

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jeedom/jeehost/internal/deploy"
	"github.com/jeedom/jeehost/internal/tasks"
)

func TestStorageCleanupRequiresExplicitBoundedConfirmation(t *testing.T) {
	m := tasks.New(t.TempDir(), t.TempDir())
	d := deploy.New(m, "disabled test deployment")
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
		body, token string
		code        int
	}{
		{`{"confirm":true,"revision":"` + strings.Repeat("a", 64) + `"}`, "", 403},
		{`{}`, session.Token, 400},
		{`{"confirm":false,"revision":"` + strings.Repeat("a", 64) + `"}`, session.Token, 400},
		{`{"confirm":true,"revision":"abc"}`, session.Token, 400},
		{`{"confirm":true,"revision":"` + strings.Repeat("a", 64) + `","volumes":true}`, session.Token, 400},
	} {
		r := httptest.NewRequest("POST", "http://localhost/api/v1/storage/clean-images", strings.NewReader(tc.body))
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
		t.Fatal(items, err)
	}
}

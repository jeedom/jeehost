package web

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jeedom/jeehost/internal/tasks"
	"github.com/jeedom/jeehost/internal/update"
)

type fakeUpdates struct {
	checks    int
	version   string
	ctx       context.Context
	channel   update.Channel
	automatic bool
}

func (f *fakeUpdates) SetAutomatic(enabled bool) error {
	f.automatic = enabled
	return nil
}

func (f *fakeUpdates) Status() update.WebStatus {
	return update.WebStatus{Enabled: true, State: "available", Result: update.Result{Latest: "0.1.2", Available: true}}
}
func (f *fakeUpdates) Check(ctx context.Context, channel update.Channel) error {
	f.channel = channel
	f.checks++
	f.ctx = ctx
	return ctx.Err()
}
func (f *fakeUpdates) Start(ctx context.Context, version string, channel update.Channel) (update.WorkerRequest, error) {
	f.channel = channel
	f.version = version
	f.ctx = ctx
	return update.WorkerRequest{ID: "request", Version: version, Status: "starting"}, ctx.Err()
}

func TestWebUpdateRoutesValidateInputAndSurviveBrowserCancellation(t *testing.T) {
	m := tasks.New(t.TempDir(), t.TempDir())
	u := &fakeUpdates{}
	h, err := newTestHandler(t, Options{Context: context.Background(), Snapshot: func() Status { return Status{} }, Tasks: m, Updates: u})
	if err != nil {
		t.Fatal(err)
	}
	session := httptest.NewRecorder()
	h.ServeHTTP(session, httptest.NewRequest("GET", "http://localhost/api/v1/session", nil))
	var token struct {
		Token string `json:"csrf_token"`
	}
	json.Unmarshal(session.Body.Bytes(), &token)
	call := func(method, path, body string, csrf bool) *httptest.ResponseRecorder {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		r := httptest.NewRequest(method, "http://localhost"+path, strings.NewReader(body)).WithContext(ctx)
		r.Header.Set("Content-Type", "application/json")
		if csrf {
			r.Header.Set("X-Jeehost-CSRF", token.Token)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	if w := call("POST", "/api/v1/update/check", "{}", false); w.Code != 403 {
		t.Fatal("missing csrf accepted", w.Code)
	}
	if w := call("POST", "/api/v1/update/automatic", `{"enabled":true}`, false); w.Code != 403 || u.automatic {
		t.Fatal("automatic setting bypassed csrf", w.Code)
	}
	for _, body := range []string{`{}`, `{"enabled":null}`, `{"enabled":"true"}`, `{"enabled":true,"unknown":1}`} {
		if w := call("POST", "/api/v1/update/automatic", body, true); w.Code != 400 {
			t.Fatal("invalid automatic setting accepted", body, w.Code)
		}
	}
	if w := call("POST", "/api/v1/update/automatic", `{"enabled":true}`, true); w.Code != 200 || !u.automatic {
		t.Fatal("automatic enable failed", w.Code)
	}
	if w := call("POST", "/api/v1/update/automatic", `{"enabled":false}`, true); w.Code != 200 || u.automatic {
		t.Fatal("automatic disable failed", w.Code)
	}
	if w := call("GET", "/api/v1/update/automatic", "", true); w.Code != 404 {
		t.Fatal("GET automatic mutation accepted", w.Code)
	}
	if w := call("POST", "/api/v1/update/check", "{}", true); w.Code != 202 || u.checks != 1 || u.ctx.Err() != nil {
		t.Fatal("browser context cancelled check", w.Code)
	}
	if w := call("POST", "/api/v1/update/check", `{"channel":"beta"}`, true); w.Code != 202 || u.channel != update.Beta {
		t.Fatal("beta check channel lost", w.Code, u.channel)
	}
	if w := call("POST", "/api/v1/update/check", `{"channel":"nightly"}`, true); w.Code != 400 || u.checks != 2 {
		t.Fatal("unknown channel accepted", w.Code, u.checks)
	}
	if w := call("POST", "/api/v1/update", `{"version":"0.1.2","command":"bad"}`, true); w.Code != 400 {
		t.Fatal("unknown arguments accepted", w.Code)
	}
	if w := call("GET", "/api/v1/update", "", true); w.Code != 404 {
		t.Fatal("GET mutation accepted", w.Code)
	}
	if w := call("POST", "/api/v1/update", `{"version":"0.1.2","channel":"beta"}`, true); w.Code != 202 || u.version != "0.1.2" || u.channel != update.Beta {
		t.Fatal("update not detached from request", w.Code, w.Body)
	}
	if w := call("GET", "/api/v1/status", "", true); w.Code != 200 || !strings.Contains(w.Body.String(), `"self_update"`) {
		t.Fatal("update status missing", w.Code)
	}
}

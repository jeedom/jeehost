package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jeedom/jeehost/internal/auth"
	"github.com/jeedom/jeehost/internal/deploy"
	"github.com/jeedom/jeehost/internal/docker"
	"github.com/jeedom/jeehost/internal/lock"
	"github.com/jeedom/jeehost/internal/tasks"
)

type containerDetailsEngine struct {
	deploy.Engine
	err     error
	reveals int
}

func (*containerDetailsEngine) Negotiate(context.Context) (docker.Version, error) {
	return docker.Version{}, nil
}
func (*containerDetailsEngine) Close() {}
func (e *containerDetailsEngine) ContainerDetails(_ context.Context, id string) (docker.ContainerDetails, error) {
	return docker.ContainerDetails{ID: id, Name: "/jeedom"}, e.err
}
func (e *containerDetailsEngine) ContainerEnvironmentValue(_ context.Context, id string, index int, name string) (string, error) {
	e.reveals++
	if e.err != nil {
		return "", e.err
	}
	if id != strings.Repeat("a", 64) || index != 1 || name != "PASSWORD" {
		return "", docker.ErrEnvironmentNotFound
	}
	return "one-request-secret", nil
}

func TestContainerDetailsPrivateReadAndFailures(t *testing.T) {
	id := strings.Repeat("a", 64)
	path := "/api/v1/containers/" + id + "/info"
	sessions, err := auth.New(testAuthBackend{}, "", "test", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer sessions.Close()
	private, _ := New(Options{Auth: sessions})
	r := httptest.NewRequest("GET", "https://localhost"+path, nil)
	r.Header.Set("Authorization", "Bearer machine-key")
	w := httptest.NewRecorder()
	private.ServeHTTP(w, r)
	if w.Code != 401 {
		t.Fatal("lecture sans session humaine", w.Code)
	}
	m := tasks.New(t.TempDir(), t.TempDir())
	d := deploy.New(m, "")
	engine := &containerDetailsEngine{}
	d.Engine = func() (deploy.Engine, error) { return engine, nil }
	h, err := newTestHandler(t, Options{Tasks: m, Installation: d, Snapshot: func() Status { return Status{Observation: true} }})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		target  string
		failure error
		code    int
	}{
		{id, nil, 200}, {"jeedom", nil, 400}, {id, docker.ErrNotFound, 404}, {id, lock.ErrBusy, 409},
	} {
		engine.err = tc.failure
		w = httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", "https://localhost/api/v1/containers/"+tc.target+"/info", nil))
		if w.Code != tc.code {
			t.Fatal(tc, w.Code, w.Body)
		}
		if w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("configuration mise en cache")
		}
	}
	engine.err = nil
	w = httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "https://localhost"+path, nil))
	if w.Code == 200 {
		t.Fatal("mutation acceptée")
	}
}

func TestEnvironmentRevealRequiresHumanSessionCSRFAndExactVariable(t *testing.T) {
	id := strings.Repeat("a", 64)
	path := "/api/v1/containers/" + id + "/environment/reveal"
	sessions, err := auth.New(testAuthBackend{}, "", "test", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer sessions.Close()
	token, session, err := sessions.Login(context.Background(), "fixture", "fixture")
	if err != nil {
		t.Fatal(err)
	}
	m := tasks.New(t.TempDir(), t.TempDir())
	d := deploy.New(m, "observation only")
	engine := &containerDetailsEngine{}
	d.Engine = func() (deploy.Engine, error) { return engine, nil }
	h, err := New(Options{Auth: sessions, Tasks: m, Installation: d})
	if err != nil {
		t.Fatal(err)
	}
	call := func(method, target, body string, cookie bool, csrf, origin string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "https://localhost"+target, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Authorization", "Bearer machine-key")
		r.Header.Set("X-Jeehost-CSRF", csrf)
		if cookie {
			r.AddCookie(&http.Cookie{Name: sessionCookie, Value: token})
		}
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	for _, tc := range []struct {
		name, method, target, body, csrf, origin string
		cookie                                   bool
		code                                     int
	}{
		{"machine key is not a human session", "POST", path, `{"index":1,"name":"PASSWORD"}`, session.CSRF, "", false, 401},
		{"CSRF required", "POST", path, `{"index":1,"name":"PASSWORD"}`, "", "", true, 403},
		{"foreign origin", "POST", path, `{"index":1,"name":"PASSWORD"}`, session.CSRF, "https://attacker.example", true, 403},
		{"GET cannot reveal", "GET", path, "", session.CSRF, "", true, 404},
		{"missing position", "POST", path, `{"name":"PASSWORD"}`, session.CSRF, "", true, 400},
		{"negative position", "POST", path, `{"index":-1,"name":"PASSWORD"}`, session.CSRF, "", true, 400},
		{"invalid ID", "POST", "/api/v1/containers/jeedom/environment/reveal", `{"index":1,"name":"PASSWORD"}`, session.CSRF, "", true, 400},
		{"replaced variable", "POST", path, `{"index":1,"name":"OTHER"}`, session.CSRF, "", true, 404},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := call(tc.method, tc.target, tc.body, tc.cookie, tc.csrf, tc.origin)
			if w.Code != tc.code || strings.Contains(w.Body.String(), "one-request-secret") || w.Header().Get("Cache-Control") != "no-store" {
				t.Fatal(w.Code, w.Body, w.Header())
			}
		})
	}
	for _, failure := range []struct {
		err  error
		code int
	}{{lock.ErrBusy, 409}, {docker.ErrNotFound, 404}} {
		engine.err = failure.err
		w := call("POST", path, `{"index":1,"name":"PASSWORD"}`, true, session.CSRF, "")
		if w.Code != failure.code {
			t.Fatal(w.Code, w.Body)
		}
	}
	engine.err = nil
	w := call("POST", path, `{"index":1,"name":"PASSWORD"}`, true, session.CSRF, "")
	var result struct {
		Index int    `json:"index"`
		Name  string `json:"name"`
		Value string `json:"value"`
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &result) != nil || result.Index != 1 || result.Name != "PASSWORD" || result.Value != "one-request-secret" || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal(w.Code, w.Body, w.Header())
	}
	if err := sessions.Logout(session.ID); err != nil {
		t.Fatal(err)
	}
	count := engine.reveals
	w = call("POST", path, `{"index":1,"name":"PASSWORD"}`, true, session.CSRF, "")
	if w.Code != 401 || engine.reveals != count {
		t.Fatal("session révoquée a révélé une valeur", w.Code)
	}
}

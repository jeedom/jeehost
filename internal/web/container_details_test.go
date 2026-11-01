package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jeedom/jeego/internal/auth"
	"github.com/jeedom/jeego/internal/deploy"
	"github.com/jeedom/jeego/internal/docker"
	"github.com/jeedom/jeego/internal/lock"
	"github.com/jeedom/jeego/internal/tasks"
)

type containerDetailsEngine struct {
	deploy.Engine
	err error
}

func (*containerDetailsEngine) Negotiate(context.Context) (docker.Version, error) {
	return docker.Version{}, nil
}
func (*containerDetailsEngine) Close() {}
func (e *containerDetailsEngine) ContainerDetails(_ context.Context, id string) (docker.ContainerDetails, error) {
	return docker.ContainerDetails{ID: id, Name: "/jeedom"}, e.err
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

package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeedom/jeehost/internal/deploy"
	"github.com/jeedom/jeehost/internal/docker"
	"github.com/jeedom/jeehost/internal/tasks"
)

type webAccountEngine struct {
	deploy.Engine
	container docker.Container
	volumes   map[string]docker.Volume
	calls     int
	password  string
}

func (*webAccountEngine) Negotiate(context.Context) (docker.Version, error) {
	return docker.Version{}, nil
}
func (e *webAccountEngine) Container(context.Context, string) (docker.Container, error) {
	return e.container, nil
}
func (e *webAccountEngine) Containers(context.Context) ([]docker.Container, error) {
	return []docker.Container{e.container}, nil
}
func (e *webAccountEngine) Volume(_ context.Context, name string) (docker.Volume, error) {
	return e.volumes[name], nil
}
func (*webAccountEngine) Close() {}
func (e *webAccountEngine) Exec(ctx context.Context, _ string, argv []string) ([]byte, error) {
	e.calls++
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if argv[6] == "list" {
		return []byte("admin\n"), nil
	}
	e.password = argv[8]
	return nil, nil
}

func TestPasswordHTTPBoundariesServiceContextAndPrivateResult(t *testing.T) {
	root := t.TempDir()
	tm := tasks.New(filepath.Join(root, "state"), filepath.Join(root, "run"))
	m := deploy.New(tm, "")
	m.ExtraBinds = nil
	s := deploy.State{SchemaVersion: 1, ID: strings.Repeat("a", 32), Settings: deploy.DefaultSettings(), Phase: "ready", PinnedImage: "ghcr.io/jeedom/core@sha256:" + strings.Repeat("b", 64), ImageID: "sha256:" + strings.Repeat("c", 64), ContainerID: strings.Repeat("d", 64), Mode: "auto", Desired: "running"}
	if err := deploy.SaveState(m.StatePath, s); err != nil {
		t.Fatal(err)
	}
	labels := func(role string) map[string]string {
		return map[string]string{"io.jeehost.managed": "true", "io.jeehost.instance": s.ID, "io.jeehost.role": role}
	}
	c := docker.Container{ID: s.ContainerID, Name: "/" + deploy.ContainerName, Image: s.ImageID, Config: docker.ContainerConfig{Image: s.PinnedImage, Labels: labels("jeedom"), Env: []string{"TZ=" + s.Settings.Timezone}, StopTimeout: 90}, HostConfig: docker.HostConfig{NetworkMode: "host", Privileged: true, RestartPolicy: docker.RestartPolicy{Name: "no"}}}
	c.State.Running = true
	c.HostConfig.LogConfig.Type = "json-file"
	c.HostConfig.LogConfig.Config = map[string]string{"max-size": "10m", "max-file": "3"}
	e := &webAccountEngine{container: c, volumes: map[string]docker.Volume{}}
	for name, role := range map[string]string{deploy.HTMLVolume: "html", deploy.SQLVolume: "mysql"} {
		e.volumes[name] = docker.Volume{Name: name, Driver: "local", Labels: labels(role)}
		target := "/var/www/html"
		if role == "mysql" {
			target = "/var/lib/mysql"
		}
		e.container.Mounts = append(e.container.Mounts, docker.Mount{Type: "volume", Name: name, Destination: target, RW: true})
	}
	m.Engine = func() (deploy.Engine, error) { return e, nil }
	h, err := newTestHandler(t, Options{Context: context.Background(), Tasks: tm, Installation: m, Snapshot: func() Status { return Status{Installation: deploy.Report{Enabled: true, State: &s}} }})
	if err != nil {
		t.Fatal(err)
	}
	token := ""
	call := func(method, path, body, site string, canceled bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "http://localhost"+path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-Jeehost-CSRF", token)
		r.Header.Set("Sec-Fetch-Site", site)
		if canceled {
			ctx, cancel := context.WithCancel(r.Context())
			cancel()
			r = r.WithContext(ctx)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	w := call("GET", "/api/v1/session", "", "", false)
	var session struct {
		Token string `json:"csrf_token"`
	}
	json.Unmarshal(w.Body.Bytes(), &session)
	body := `{"instance_id":"` + s.ID + `","login":"admin","confirm":true}`
	if w = call("POST", "/api/v1/jeedom/password", body, "", false); w.Code != 403 {
		t.Fatal(w.Code)
	}
	token = session.Token
	for i := 0; i < 3; i++ {
		if w = call("GET", "/api/v1/status", "", "", false); w.Code != 200 {
			t.Fatal(w.Code)
		}
	}
	if e.calls != 0 {
		t.Fatal("status queried accounts")
	}
	if w = call("GET", "/api/v1/jeedom/accounts", "", "cross-site", false); w.Code != 403 {
		t.Fatal(w.Code)
	}
	if w = call("GET", "/api/v1/jeedom/accounts", "", "", false); w.Code != 200 || !strings.Contains(w.Body.String(), `"users":["admin"]`) || e.calls != 1 {
		t.Fatal(w.Code, w.Body, e.calls)
	}
	if w = call("GET", "/api/v1/jeedom/password", "", "", false); w.Code != 404 {
		t.Fatal(w.Code)
	}
	for _, invalid := range []string{`{}`, `{"confirm":true,"login":"admin"}`, body + ` {}`, strings.TrimSuffix(body, "}") + `,"password":"chosen"}`} {
		if w = call("POST", "/api/v1/jeedom/password", invalid, "", false); w.Code != 400 {
			t.Fatal(w.Code, w.Body)
		}
	}
	if e.calls != 1 {
		t.Fatal("invalid request executed CLI")
	}
	// An accepted mutation is tied to the service, even with a lost browser.
	w = call("POST", "/api/v1/jeedom/password", body, "", true)
	if w.Code != http.StatusOK || e.password == "" || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal(w.Code, w.Body)
	}
	var result map[string]string
	json.Unmarshal(w.Body.Bytes(), &result)
	if result["password"] != e.password {
		t.Fatal("missing one-time result")
	}
	for _, path := range []string{"/api/v1/status", "/api/v1/tasks"} {
		w = call("GET", path, "", "", false)
		if w.Code != 200 || strings.Contains(w.Body.String(), e.password) {
			t.Fatal("secret exposed in polling response", w.Code)
		}
	}
}

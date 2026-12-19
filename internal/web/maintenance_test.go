package web

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeedom/jeehost/internal/deploy"
	"github.com/jeedom/jeehost/internal/host"
	"github.com/jeedom/jeehost/internal/provision"
	"github.com/jeedom/jeehost/internal/tasks"
)

func TestMaintenanceRequiresConfirmationAndSurvivesBrowserDisconnect(t *testing.T) {
	root := t.TempDir()
	m := tasks.New(filepath.Join(root, "state"), filepath.Join(root, "run"))
	d := deploy.New(m, "")
	d.StatePath = filepath.Join(root, "deployment.json")
	os.MkdirAll(filepath.Join(root, "etc"), 0700)
	os.WriteFile(filepath.Join(root, "etc/os-release"), []byte("ID=debian\nVERSION_ID=13\n"), 0600)
	entered, finish := make(chan error, 1), make(chan struct{})
	d.HostMaintenance = provision.Maintainer{Root: root, Run: func(ctx context.Context, name string, args ...string) ([]byte, error) {
		if args[len(args)-1] == "update" {
			entered <- ctx.Err()
			<-finish
		}
		if name == "apt-cache" {
			return []byte("release o=Debian,n=trixie"), nil
		}
		return nil, nil
	}}
	registerMQTTTestService(t, d)
	observation := false
	h, err := newTestHandler(t, Options{Context: context.Background(), Tasks: m, Installation: d, Snapshot: func() Status {
		return Status{Observation: observation, Host: host.Info{Systemd: true}, Installation: deploy.Report{Enabled: true}}
	}})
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
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		r := httptest.NewRequest(method, "http://localhost/api/v1/"+path, strings.NewReader(body)).WithContext(ctx)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-Jeehost-CSRF", token)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	for _, scope := range []string{"image", "host"} {
		if w = call("POST", scope+"/update", `{"confirm":true}`, ""); w.Code != 403 {
			t.Fatal(w.Code)
		}
		if w = call("POST", scope+"/update", `{}`, session.Token); w.Code != 400 {
			t.Fatal(w.Code)
		}
		if w = call("POST", scope+"/check", `{"command":"rm"}`, session.Token); w.Code != 400 {
			t.Fatal(w.Code)
		}
		if w = call("POST", scope+"/shell", `{}`, session.Token); w.Code != 400 {
			t.Fatal(w.Code)
		}
		if w = call("GET", scope+"/update", `{}`, ""); w.Code != 404 {
			t.Fatal(w.Code)
		}
	}
	for _, path := range []string{"image/revert", "services/mosquitto/revert"} {
		for _, body := range []string{`{}`, `{"confirm":true}`, `{"image":"sha256:previous"}`, `{"confirm":true,"image":"sha256:previous","version":"latest"}`, `{"confirm":true,"image":"sha256:previous","force":true}`} {
			if w = call("POST", path, body, session.Token); w.Code != 400 {
				t.Fatal(path, body, w.Code, w.Body)
			}
		}
		if w = call("POST", path, `{"confirm":true,"image":"sha256:previous"}`, ""); w.Code != 403 {
			t.Fatal(path, w.Code)
		}
	}
	if w = call("POST", "host/update", `{"confirm":true,"force":true}`, session.Token); w.Code != 400 {
		t.Fatal(w.Code)
	}
	for _, body := range []string{`{"confirm":true,"strategy":"unknown"}`, `{"confirm":true,"strategy":"restore"}`, `{"confirm":false,"strategy":"direct"}`} {
		if w = call("POST", "image/update", body, session.Token); w.Code != 400 {
			t.Fatal(body, w.Code, w.Body)
		}
	}
	const automatic = "host/unattended-upgrades"
	const disable = `{"enabled":false}`
	observation = true
	if w = call("GET", automatic, "", ""); w.Code != 200 || !strings.Contains(w.Body.String(), `"enabled":false`) {
		t.Fatal(w.Code, w.Body)
	}
	if w = call("POST", automatic, disable, session.Token); w.Code != 409 {
		t.Fatal(w.Code, w.Body)
	}
	observation = false
	if w = call("POST", automatic, disable, ""); w.Code != 403 {
		t.Fatal(w.Code, w.Body)
	}
	for _, invalid := range []string{`{}`, `{"enabled":null}`, `{"enabled":"false"}`, `{"enabled":true,"package":"other"}`, `{"frequency":"never"}`, `{"frequency":"daily","enabled":false}`} {
		if w = call("POST", automatic, invalid, session.Token); w.Code != 400 {
			t.Fatal(invalid, w.Code, w.Body)
		}
	}
	if w = call("POST", "host/update", `{"confirm":true,"strategy":"restore"}`, session.Token); w.Code != 400 {
		t.Fatal(w.Code, w.Body)
	}
	if w = call("POST", "host/check", `{}`, session.Token); w.Code != 202 {
		t.Fatal(w.Code, w.Body)
	}
	if err = <-entered; err != nil {
		t.Fatal("browser cancellation propagated", err)
	}
	busy := call("POST", automatic, disable, session.Token)
	w = call("POST", "image/check", `{}`, session.Token)
	close(finish)
	m.Wait()
	if w.Code != 409 || busy.Code != 409 {
		t.Fatal("concurrent maintenance allowed", w.Code, busy.Code)
	}
	items, err := m.List()
	if err != nil || len(items) != 1 || items[0].Status != "succeeded" {
		t.Fatal(items, err)
	}
	if w = call("POST", automatic, disable, session.Token); w.Code != 202 {
		t.Fatal(w.Code, w.Body)
	}
	m.Wait()
	items, err = m.List()
	if err != nil || len(items) != 2 || items[0].Kind != "host-unattended-upgrades" || items[0].Status != "succeeded" {
		t.Fatal(items, err)
	}
}

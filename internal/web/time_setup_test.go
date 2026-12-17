package web

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeedom/jeehost/internal/host"
	"github.com/jeedom/jeehost/internal/tasks"
)

func TestChronySetupTaskIsDetachedExclusiveAndHandlesInstallationFailure(t *testing.T) {
	for _, fail := range []bool{false, true} {
		t.Run(map[bool]string{false: "success", true: "package failure"}[fail], func(t *testing.T) {
			root := t.TempDir()
			os.MkdirAll(filepath.Join(root, "run/systemd/system"), 0755)
			os.MkdirAll(filepath.Join(root, "etc/chrony"), 0755)
			os.WriteFile(filepath.Join(root, "etc/chrony/chrony.conf"), []byte("pool pool.ntp.org iburst\n"), 0644)
			m := tasks.New(filepath.Join(root, "state"), filepath.Join(root, "run"))
			entered, finish := make(chan error, 1), make(chan struct{})
			active, enabled, competitor := false, false, true
			control := &host.Controller{Root: root, Run: func(ctx context.Context, n string, a ...string) ([]byte, error) {
				if ctx.Err() != nil {
					t.Error("browser cancellation propagated", ctx.Err())
				}
				if fail {
					t.Error("services touched after package failure", n, a)
				}
				if n == "systemctl" {
					switch a[0] {
					case "show":
						state, boot := "inactive", "disabled"
						if active {
							state = "active"
						}
						if enabled {
							boot = "enabled"
						}
						out := "Id=chrony.service\nLoadState=loaded\nActiveState=" + state + "\nUnitFileState=" + boot
						if competitor {
							out += "\n\nId=systemd-timesyncd.service\nLoadState=loaded\nActiveState=active\nUnitFileState=enabled"
						}
						return []byte(out), nil
					case "disable":
						competitor = false
					case "enable":
						active, enabled = true, true
					}
				}
				return nil, nil
			}}
			h, err := newTestHandler(t, Options{Context: context.Background(), Tasks: m, Host: control, Snapshot: func() Status { return Status{} }, InstallChrony: func(ctx context.Context, step func(string) error) error {
				entered <- ctx.Err()
				<-finish
				if fail {
					return errors.New("fixture package failure")
				}
				return step("Paquet Chrony installé")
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
			call := func(path string) *httptest.ResponseRecorder {
				ctx, cancel := context.WithCancel(context.Background())
				cancel()
				r := httptest.NewRequest("POST", "http://localhost/api/v1/host/"+path, strings.NewReader("{}")).WithContext(ctx)
				r.Header.Set("Content-Type", "application/json")
				r.Header.Set("X-Jeehost-CSRF", session.Token)
				w := httptest.NewRecorder()
				h.ServeHTTP(w, r)
				return w
			}
			if w = call("time/setup"); w.Code != 202 {
				t.Fatal(w.Code, w.Body)
			}
			if err = <-entered; err != nil {
				t.Fatal(err)
			}
			w = call("time/setup")
			close(finish)
			m.Wait()
			if w.Code != 409 {
				t.Fatal("duplicate setup accepted", w.Code)
			}
			items, err := m.List()
			if err != nil || len(items) != 1 || items[0].Kind != "host-time-setup" {
				t.Fatal(items, err)
			}
			want := "succeeded"
			if fail {
				want = "failed"
			}
			if items[0].Status != want || !fail && (!active || !enabled || competitor) {
				t.Fatal(items, active, enabled, competitor)
			}
		})
	}
}

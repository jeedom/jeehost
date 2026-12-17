package web

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeedom/jeehost/internal/atomicfile"
	"github.com/jeedom/jeehost/internal/host"
	"github.com/jeedom/jeehost/internal/tasks"
)

func TestHostActionsBoundaryAndSharedLock(t *testing.T) {
	root := t.TempDir()
	m := tasks.New(filepath.Join(root, "state"), filepath.Join(root, "run"))
	os.MkdirAll(filepath.Join(root, "run/systemd/system"), 0755)
	observation := false
	entered, finish := make(chan struct{}), make(chan struct{})
	control := &host.Controller{Root: root, Run: func(ctx context.Context, n string, a ...string) ([]byte, error) {
		if n == "systemd-run" {
			if ctx.Err() != nil {
				t.Error("browser context used")
			}
			close(entered)
			<-finish
		}
		return nil, nil
	}}
	h, err := newTestHandler(t, Options{Context: context.Background(), Tasks: m, Host: control, Snapshot: func() Status { return Status{Observation: observation} }})
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "http://localhost/api/v1/session", nil))
	var session struct {
		Token string `json:"csrf_token"`
	}
	json.Unmarshal(w.Body.Bytes(), &session)
	call := func(path, body, token string) *httptest.ResponseRecorder {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		r := httptest.NewRequest("POST", "http://localhost/api/v1/host/"+path, strings.NewReader(body)).WithContext(ctx)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-Jeehost-CSRF", token)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	token := session.Token
	for _, test := range []struct {
		path, body, token string
		code              int
	}{
		{"power", `{"action":"reboot","confirm":true}`, "", 403},
		{"power", `{"action":"reboot"}`, token, 400},
		{"power", `{"action":"shell","confirm":true}`, token, 400},
		{"power", `{"action":"poweroff","confirm":true,"command":"x"}`, token, 400},
		{"time", `{"timezone":"UTC","servers":["x\nNTP=bad"]}`, token, 400},
		{"time/sync", `{"command":"x"}`, token, 400},
		{"time/setup", `{}`, "", 403},
		{"time/setup", `{"package":"arbitrary"}`, token, 400},
		{"hostname", `{"hostname":"jeedom"}`, "", 403},
		{"hostname", `{"hostname":"bad name"}`, token, 400},
		{"hostname", `{"hostname":"jeedom","command":"x"}`, token, 400},
	} {
		if w := call(test.path, test.body, test.token); w.Code != test.code {
			t.Fatal(test.path, w.Code, w.Body)
		}
	}
	observation = true
	if w = call("hostname", `{"hostname":"jeedom"}`, token); w.Code != 409 {
		t.Fatal(w.Code, w.Body)
	}
	if w = call("power", `{"action":"reboot","confirm":true}`, token); w.Code != 409 {
		t.Fatal(w.Code, w.Body)
	}
	if w = call("time/setup", `{}`, token); w.Code != 409 {
		t.Fatal(w.Code, w.Body)
	}
	observation = false
	if w = call("power", `{"action":"reboot","confirm":true}`, token); w.Code != 202 {
		t.Fatal(w.Code, w.Body)
	}
	<-entered
	if w = call("hostname", `{"hostname":"jeedom"}`, token); w.Code != 409 {
		t.Fatal("concurrent hostname change accepted", w.Code)
	}
	if w = call("time/sync", `{}`, token); w.Code != 409 {
		t.Fatal("concurrent sync accepted", w.Code)
	}
	if w = call("time/setup", `{}`, token); w.Code != 409 {
		t.Fatal("concurrent setup accepted", w.Code)
	}
	close(finish)
	m.Wait()
	if w = call("hostname", `{"hostname":"jeedom"}`, token); w.Code != 409 {
		t.Fatal("hostname change allowed during pending reboot", w.Code)
	}
	if w = call("time/sync", `{}`, token); w.Code != 409 {
		t.Fatal("work allowed during pending reboot", w.Code)
	}
	w = httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "http://localhost/api/v1/status", nil))
	if !strings.Contains(w.Body.String(), `"action":"reboot"`) {
		t.Fatal(w.Body)
	}
}

func TestHostnameTaskSurvivesBrowserCancellation(t *testing.T) {
	root := t.TempDir()
	m := tasks.New(filepath.Join(root, "state"), filepath.Join(root, "run"))
	if err := os.MkdirAll(filepath.Join(root, "run/systemd/system"), 0755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "etc/hosts")
	if err := atomicfile.Write(path, []byte("127.0.0.1 localhost\n127.0.1.1 old\n"), 0644); err != nil {
		t.Fatal(err)
	}
	changed := false
	control := &host.Controller{Root: root, Run: func(ctx context.Context, n string, args ...string) ([]byte, error) {
		if ctx.Err() != nil {
			t.Error("browser cancellation reached accepted task", ctx.Err())
		}
		if args[len(args)-1] == "status" {
			return []byte("old\n"), nil
		}
		changed = n == "hostnamectl" && args[len(args)-1] == "jeedom-luna"
		return nil, nil
	}}
	h, err := newTestHandler(t, Options{Context: context.Background(), Tasks: m, Host: control, Snapshot: func() Status { return Status{} }})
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
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	r := httptest.NewRequest("POST", "http://localhost/api/v1/host/hostname", strings.NewReader(`{"hostname":"jeedom-luna"}`)).WithContext(ctx)
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-Jeehost-CSRF", session.Token)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 202 {
		t.Fatal(w.Code, w.Body)
	}
	m.Wait()
	items, err := m.List()
	if err != nil || len(items) != 1 || items[0].Kind != "host-hostname-configure" || items[0].Status != "succeeded" || !changed {
		t.Fatal("hostname task failed", items, err, changed)
	}
	data, _ := os.ReadFile(path)
	if !strings.Contains(string(data), "127.0.1.1\tjeedom-luna") {
		t.Fatal("local resolution not updated", string(data))
	}
}

func TestHostnameAccessIncludesCurrentAndStartupNames(t *testing.T) {
	current, err := os.Hostname()
	if err != nil {
		t.Fatal(err)
	}
	a := &API{hostname: "previous-jeedom-name"}
	for _, name := range []string{"previous-jeedom-name:81", "previous-jeedom-name.local:81", current + ":81", strings.ToUpper(current) + ".local:81", "127.0.0.1:81"} {
		if !a.allowedHost(name) {
			t.Fatal("local name rejected after rename", name)
		}
	}
	if a.allowedHost("foreign.example:81") {
		t.Fatal("foreign hostname accepted")
	}
	a.hostname = "jeedom.home.arpa"
	for _, name := range []string{"jeedom.home.arpa:81", "jeedom:81", "jeedom.local:81"} {
		if !a.allowedHost(name) {
			t.Fatal("local alias of FQDN rejected", name)
		}
	}
}

func TestHardwareReadIsAvailableInObservationWithoutCommands(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "proc"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "proc/cpuinfo"), []byte("processor : 0\nmodel name : fixture CPU\n"), 0644); err != nil {
		t.Fatal(err)
	}
	h, err := newTestHandler(t, Options{Host: &host.Controller{Root: root, Run: func(context.Context, string, ...string) ([]byte, error) {
		t.Fatal("inventory executed a command")
		return nil, nil
	}}, Snapshot: func() Status { return Status{Observation: true} }})
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "http://localhost/api/v1/host/hardware", nil))
	var info host.Hardware
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &info) != nil || info.CPU != "fixture CPU" || info.CPUCount != 1 {
		t.Fatal(w.Code, w.Body)
	}
	if w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("inventory can be cached")
	}
}

func TestHostRebootSchedulePreviewAndSave(t *testing.T) {
	root := t.TempDir()
	for _, path := range []string{"etc", "run/systemd/system"} {
		if err := os.MkdirAll(filepath.Join(root, path), 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("/usr/share/zoneinfo/Etc/UTC", filepath.Join(root, "etc/localtime")); err != nil {
		t.Fatal(err)
	}
	manager := tasks.New(filepath.Join(root, "state"), filepath.Join(root, "run"))
	controller := &host.Controller{Root: root}
	observation := false
	handler, err := newTestHandler(t, Options{
		Tasks: manager, Host: controller, Reboot: host.NewRebootScheduler(controller, manager),
		Snapshot: func() Status { return Status{Host: host.Info{Systemd: true}, Observation: observation} },
	})
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest("GET", "http://localhost/api/v1/session", nil))
	var session struct {
		Token string `json:"csrf_token"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &session); err != nil || session.Token == "" {
		t.Fatal(w.Body, err)
	}
	call := func(method, suffix, body, token string, want int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, "http://localhost/api/v1/host/reboot-schedule"+suffix, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-Jeehost-CSRF", token)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s: %d %s", method, suffix, w.Code, w.Body)
		}
		return w
	}
	const plan = `{"enabled":true,"frequency":"monthly","day":31,"time":"03:00"}`
	call("POST", "", plan, "", 403)
	call("POST", "", `{"enabled":true,"frequency":"monthly","day":32,"time":"03:00"}`, session.Token, 400)
	w = call("POST", "/preview", plan, session.Token, 200)
	if !strings.Contains(w.Body.String(), `"next_at"`) {
		t.Fatal(w.Body)
	}
	w = call("GET", "", "", "", 200)
	if !strings.Contains(w.Body.String(), `"enabled":false`) {
		t.Fatal("preview was persisted", w.Body)
	}
	readInitialStatus := func() *rebootScheduleReport {
		t.Helper()
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest("GET", "http://localhost/api/v1/status", nil))
		var status Status
		if err := json.Unmarshal(w.Body.Bytes(), &status); err != nil || w.Code != 200 || status.RebootSchedule == nil {
			t.Fatal("schedule missing from the first status response", w.Code, err, w.Body)
		}
		return status.RebootSchedule
	}
	if report := readInitialStatus(); report.RebootScheduleStatus == nil || !report.Editable || report.Settings.Enabled || report.NextAt != nil {
		t.Fatal("disabled schedule expected in initial status", report)
	}
	observation = true
	if report := readInitialStatus(); report.Editable {
		t.Fatal("schedule editable in observation mode", report)
	}
	call("POST", "", plan, session.Token, 409)
	observation = false
	call("POST", "", plan, session.Token, 200)
	w = call("GET", "", "", "", 200)
	if !strings.Contains(w.Body.String(), `"enabled":true,"frequency":"monthly","day":31`) {
		t.Fatal("plan was not persisted", w.Body)
	}
	if report := readInitialStatus(); report.RebootScheduleStatus == nil || !report.Settings.Enabled || report.NextAt == nil {
		t.Fatal("next restart missing from host status", report)
	}
	call("POST", "", strings.Replace(plan, "true", "false", 1), session.Token, 200)
	w = call("GET", "", "", "", 200)
	if strings.Contains(w.Body.String(), `"next_at"`) {
		t.Fatal("disabled plan still has an occurrence", w.Body)
	}
}

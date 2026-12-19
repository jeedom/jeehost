package integration

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeedom/jeehost/internal/atomicfile"
	"github.com/jeedom/jeehost/internal/deploy"
	"github.com/jeedom/jeehost/internal/docker"
	"github.com/jeedom/jeehost/internal/host"
	"github.com/jeedom/jeehost/internal/network"
	"github.com/jeedom/jeehost/internal/provision"
	"github.com/jeedom/jeehost/internal/tasks"
)

const testKey = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

func fixture(t *testing.T, work tasks.Work) (Options, *tasks.Manager) {
	t.Helper()
	root := t.TempDir()
	m := tasks.New(filepath.Join(root, "state"), filepath.Join(root, "run"))
	options := Options{Context: context.Background(), Tasks: m, Authenticate: func(key string) bool { return key == testKey }, Snapshot: func() Snapshot {
		return Snapshot{Version: "test", Services: []deploy.ServiceStatus{{ID: "mosquitto", Name: "Mosquitto", Status: "running"}}}
	}, Services: func() []deploy.ServiceDefinition {
		return []deploy.ServiceDefinition{{ID: "mosquitto", Actions: []string{"install", "start", "stop", "restart", "recreate", "update", "remove"}, Status: func(context.Context) deploy.ServiceStatus {
			return deploy.ServiceStatus{ID: "mosquitto", Status: "running"}
		}, Work: func(string) tasks.Work { return work }, Logs: func(context.Context) (string, error) { return "test logs", nil }}}
	}}
	return options, m
}

func request(h http.Handler, method, path, body string, headers map[string]string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "http://127.0.0.1:82"+path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json; charset=utf-8")
	for k, v := range headers {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestHostRebootScheduleMachineAPI(t *testing.T) {
	options, manager := fixture(t, nil)
	root := t.TempDir()
	for _, path := range []string{"etc", "run/systemd/system"} {
		if err := os.MkdirAll(filepath.Join(root, path), 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("/usr/share/zoneinfo/Etc/UTC", filepath.Join(root, "etc/localtime")); err != nil {
		t.Fatal(err)
	}
	scheduler := host.NewRebootScheduler(&host.Controller{Root: root}, manager)
	options.Settings.Reboot = scheduler
	observation := false
	options.Snapshot = func() Snapshot { return Snapshot{Host: host.Info{Systemd: true}, Observation: observation} }
	handler := New(options)
	path := "/api/v1/host/reboot-schedule"
	headers := map[string]string{"Authorization": "Bearer " + testKey}
	input := `{"enabled":true,"frequency":"weekly","day":7,"time":"04:00"}`
	if got := request(handler, "POST", path, input, nil); got.Code != 401 {
		t.Fatal(got.Code, got.Body)
	}
	if got := request(handler, "POST", path, `{"enabled":true,"frequency":"weekly","day":0,"time":"04:00"}`, headers); got.Code != 400 {
		t.Fatal(got.Code, got.Body)
	}
	got := request(handler, "POST", path, input, headers)
	var report struct {
		host.RebootScheduleStatus
		Editable bool `json:"editable"`
	}
	if err := json.Unmarshal(got.Body.Bytes(), &report); got.Code != 200 || err != nil ||
		!report.Editable || !report.Settings.Enabled || report.Settings.Day != 7 || report.NextAt == nil {
		t.Fatal(got.Code, got.Body, err)
	}
	saved, err := scheduler.Status(nil)
	if err != nil || saved.Settings != report.Settings {
		t.Fatal("le planning doit être enregistré dans le planificateur commun", saved, err)
	}

	observation = true
	if got := request(handler, "POST", path, input, headers); got.Code != 409 {
		t.Fatal(got.Code, got.Body)
	}
	got = request(handler, "GET", path, "", headers)
	if err := json.Unmarshal(got.Body.Bytes(), &report); got.Code != 200 || err != nil || report.Editable || !report.Settings.Enabled {
		t.Fatal(got.Code, got.Body, err)
	}
}

func TestHostUnattendedMachineAPI(t *testing.T) {
	options, manager := fixture(t, nil)
	root := t.TempDir()
	last := time.Date(2026, 12, 16, 6, 15, 0, 0, time.Local)
	for file, data := range map[string]string{
		"etc/os-release":                     "ID=debian\nVERSION_ID=13\n",
		"usr/bin/unattended-upgrade":         "",
		"usr/share/jeehost-image/image.json": `{"unattended_frequency":"weekly"}`,
		"var/lib/apt/periodic/upgrade-stamp": "",
		"var/lib/apt/periodic/update-stamp":  "",
	} {
		if err := atomicfile.Write(filepath.Join(root, file), []byte(data), 0755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chtimes(filepath.Join(root, "var/lib/apt/periodic/upgrade-stamp"), last, last); err != nil {
		t.Fatal(err)
	}
	snapshot := Snapshot{Jeedom: deploy.Report{Enabled: true}, Host: host.Info{Systemd: true, MachineType: "Luna"}}
	options.Snapshot = func() Snapshot { return snapshot }
	options.Installation = deploy.New(manager, "")
	options.Installation.HostMaintenance = provision.Maintainer{Root: root, Run: func(_ context.Context, name string, args ...string) ([]byte, error) {
		switch name {
		case "apt-config":
			policy, _ := os.ReadFile(filepath.Join(root, "etc/apt/apt.conf.d/99zz-jeehost-security-upgrades"))
			if strings.Contains(string(policy), `Unattended-Upgrade "1"`) {
				return []byte("Upgrade='1'\nLists='1'\n"), nil
			}
			return []byte("Upgrade='0'\n"), nil
		case "dpkg-query":
			return []byte("unattended-upgrades\tinstalled\nneedrestart\tinstalled\n"), nil
		case "systemd-id128":
			return []byte("00000001000000020000000000000000"), nil
		case "systemctl":
			if args[0] == "enable" {
				return nil, nil
			}
			return []byte(strings.Repeat("ActiveState=active\nUnitFileState=enabled\n\n", 2)), nil
		default:
			return nil, errors.New("unexpected command " + name)
		}
	}}
	handler := New(options)
	const path = "/api/v1/host/unattended-upgrades"
	headers := map[string]string{"Authorization": "Bearer " + testKey}
	for _, method := range []string{"GET", "POST"} {
		if got := request(handler, method, path, `{"enabled":true}`, nil); got.Code != 401 {
			t.Fatal(got.Code, got.Body)
		}
	}
	for _, input := range []string{`{}`, `{"enabled":null}`, `{"enabled":1}`, `{"enabled":true,"machine":"DIY"}`, `{"enabled":true,"install_diagnostic":true}`, `{"install_diagnostic":false}`, `{"frequency":"yearly"}`, `{"frequency":""}`, `{"frequency":"daily","enabled":true}`, `{"frequency":"monthly","install_diagnostic":true}`} {
		if got := request(handler, "POST", path, input, headers); got.Code != 400 {
			t.Fatal(input, got.Code, got.Body)
		}
	}
	frequency := "weekly"
	check := func(enabled, editable, history bool) {
		t.Helper()
		got := request(handler, "GET", path, "", headers)
		var report struct {
			provision.UnattendedStatus
			Editable          bool `json:"editable"`
			FrequencyEditable bool `json:"frequency_editable"`
		}
		if err := json.Unmarshal(got.Body.Bytes(), &report); err != nil || got.Code != 200 || report.Editable != editable ||
			report.Enabled != enabled || report.Active != enabled || report.Frequency != frequency || report.FrequencyEditable != editable || report.LastUpdate == nil ||
			report.RebootRequired != snapshot.Host.RebootRequired || report.LastRun == nil || !report.LastRun.Equal(last) ||
			(report.Updated != nil) != history || history && *report.Updated != 0 {
			t.Fatal(got.Code, got.Body, err)
		}
	}
	snapshot.Observation = true
	snapshot.Host.RebootRequired = true
	check(false, false, false)
	snapshot.Host.RebootRequired = false
	if got := request(handler, "POST", path, `{"enabled":true}`, headers); got.Code != 409 {
		t.Fatal(got.Code, got.Body)
	}
	snapshot.Observation = false
	log := "2026-12-16 06:14:55,000 INFO Starting unattended upgrades script\n2026-12-16 06:14:59,000 INFO No packages found that can be upgraded unattended and no pending auto-removals\n"
	if err := atomicfile.Write(filepath.Join(root, "var/log/unattended-upgrades/unattended-upgrades.log"), []byte(log), 0644); err != nil {
		t.Fatal(err)
	}
	for _, enabled := range []bool{true, false} {
		got := request(handler, "POST", path, fmt.Sprintf(`{"enabled":%t}`, enabled), headers)
		manager.Wait()
		var task tasks.Task
		location := got.Header().Get("Location")
		if err := json.Unmarshal(got.Body.Bytes(), &task); err != nil || got.Code != 202 ||
			task.Kind != "host-unattended-upgrades" || location != "/api/v1/tasks/"+task.ID {
			t.Fatal(got.Code, got.Body, err)
		}
		done := request(handler, "GET", location, "", headers)
		if done.Code != 200 || !strings.Contains(done.Body.String(), `"status":"succeeded"`) {
			t.Fatal(done.Code, done.Body)
		}
		check(enabled, true, true)
		frequency = "monthly"
		if !enabled {
			frequency = "daily"
		}
		got = request(handler, "POST", path, fmt.Sprintf(`{"frequency":%q}`, frequency), headers)
		manager.Wait()
		done = request(handler, "GET", got.Header().Get("Location"), "", headers)
		if got.Code != 202 || done.Code != 200 || !strings.Contains(done.Body.String(), `"status":"succeeded"`) {
			t.Fatal(got.Code, done.Body)
		}
		check(enabled, true, true)
		if enabled {
			got = request(handler, "POST", path, `{"install_diagnostic":true}`, headers)
			manager.Wait()
			done = request(handler, "GET", got.Header().Get("Location"), "", headers)
			if got.Code != 202 || done.Code != 200 || !strings.Contains(done.Body.String(), `"status":"succeeded"`) {
				t.Fatal(got.Code, done.Body)
			}
			check(true, true, true)
		}
	}
}

func TestNetworkInternetCheckMachineAPI(t *testing.T) {
	options, manager := fixture(t, nil)
	options.Settings.Network = network.New(manager)
	observation := false
	options.Snapshot = func() Snapshot { return Snapshot{Observation: observation} }
	handler := New(options)
	path := "/api/v1/network/internet-check"
	headers := map[string]string{"Authorization": "Bearer " + testKey}
	set := func(body string) *httptest.ResponseRecorder { return request(handler, "POST", path, body, headers) }

	if got := request(handler, "POST", path, `{"enabled":false}`, nil); got.Code != 401 {
		t.Fatal(got.Code, got.Body)
	}
	if got := set(`{}`); got.Code != 400 {
		t.Fatal(got.Code, got.Body)
	}
	observation = true
	if got := set(`{"enabled":false}`); got.Code != 409 {
		t.Fatal(got.Code, got.Body)
	}
	observation = false
	for _, test := range []struct {
		body     string
		disabled bool
	}{{`{"enabled":false}`, true}, {`{"enabled":true}`, false}} {
		got := set(test.body)
		var task tasks.Task
		if err := json.Unmarshal(got.Body.Bytes(), &task); got.Code != 202 || err != nil ||
			task.Kind != network.InternetCheckTask || got.Header().Get("Location") != "/api/v1/tasks/"+task.ID {
			t.Fatal(got.Code, got.Body, err)
		}
		manager.Wait()
		if report := options.Settings.Network.PriorityStatus(); report.ChecksDisabled != test.disabled || report.Error != "" {
			t.Fatal(report)
		}
	}
}

func TestHotspotReservationsMachineAPI(t *testing.T) {
	options, tasksManager := fixture(t, nil)
	manager := network.New(tasksManager)
	manager.Root = t.TempDir()
	manager.BeforeChange = func(context.Context) error { return errors.New("stop before applying network settings") }
	for _, entry := range []string{"device", "wireless"} {
		if err := os.MkdirAll(filepath.Join(manager.Root, "sys/class/net/wlan0", entry), 0700); err != nil {
			t.Fatal(err)
		}
	}
	options.Settings.Network = manager
	options.Settings.WebAddress = "0.0.0.0"
	handler := New(options)
	headers := map[string]string{"Authorization": "Bearer " + testKey}
	const path = "/api/v1/network/apply"
	update := &network.HotspotReservationUpdate{
		Profile: "22222222-2222-4222-8222-222222222222",
		Entries: []network.HotspotReservation{},
	}
	for last := 2; last < 255; last++ {
		update.Entries = append(update.Entries, network.HotspotReservation{
			MAC: fmt.Sprintf("02:00:00:00:00:%02x", last),
			IP:  fmt.Sprintf("10.42.0.%d", last),
		})
	}
	body := func() string {
		data, err := json.Marshal(network.Request{Interface: "wlan0", Action: "hotspot", SSID: "Jeehost", Reservations: update})
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	if got := request(handler, "POST", path, body(), nil); got.Code != 401 {
		t.Fatal(got.Code, got.Body)
	}
	if got := request(handler, "POST", path, body()+strings.Repeat(" ", network.ApplyBodyLimit), headers); got.Code != 400 {
		t.Fatal(got.Code, got.Body)
	}
	// Both a full /24 and an empty replacement are forwarded to the network task.
	for _, entries := range [][]network.HotspotReservation{update.Entries, {}} {
		update.Entries = entries
		got := request(handler, "POST", path, body(), headers)
		var task tasks.Task
		if err := json.Unmarshal(got.Body.Bytes(), &task); got.Code != 202 || err != nil || task.Kind != "network-change" {
			t.Fatal(got.Code, got.Body, err)
		}
		tasksManager.Wait()
	}
	update.Entries = nil
	if got := request(handler, "POST", path, body(), headers); got.Code != 400 {
		t.Fatal(got.Code, got.Body)
	}
}

func TestPluginServiceRegistrationRequiresMachineWriteAccess(t *testing.T) {
	o, tasks := fixture(t, nil)
	m := deploy.New(tasks, "")
	m.StatePath = filepath.Join(t.TempDir(), "jeedom.json")
	o.Installation, o.Services = m, m.Services
	path := "/api/v1/services/third-party/definition"
	data := `{"plugin":"other_plugin","definition":{"schema_version":1,"id":"third-party","name":"Third party","containers":[{"id":"app","image":"docker.io/library/redis:7"}]}}`
	headers := map[string]string{"Authorization": "Bearer " + testKey}
	if got := request(New(o), "POST", path, data, nil); got.Code != 401 {
		t.Fatal(got.Code, got.Body)
	}
	readOnly := o
	readOnly.Snapshot = func() Snapshot { return Snapshot{Observation: true} }
	if got := request(New(readOnly), "POST", path, data, headers); got.Code != 409 {
		t.Fatal(got.Code, got.Body)
	}
	for range 2 {
		if got := request(New(o), "POST", path, data, headers); got.Code != 200 {
			t.Fatal(got.Code, got.Body)
		}
	}
	if got := request(New(o), "GET", "/api/v1/services/catalog", "", headers); got.Code != 200 || !strings.Contains(got.Body.String(), `"id":"third-party"`) {
		t.Fatal(got.Code, got.Body)
	}
}

func TestDeclaredCoreServiceRetainsOwnership(t *testing.T) {
	o, tasks := fixture(t, nil)
	m := deploy.New(tasks, "")
	m.StatePath = filepath.Join(t.TempDir(), "jeedom.json")
	o.Installation, o.Services = m, m.Services
	h := New(o)
	path := "/api/v1/services/frp-client"
	headers := map[string]string{"Authorization": "Bearer " + testKey}
	definition := `,"definition":{"schema_version":1,"id":"frp-client","name":"FRP","containers":[{"id":"frpc","image":"ghcr.io/jeedom/frp-client:latest"}]}}`
	if got := request(h, "GET", path, "", headers); got.Code != 404 {
		t.Fatal(got.Code, got.Body)
	}
	for _, source := range []string{`"plugin":"core"`, `"plugin":"other","owner":"core"`} {
		if got := request(h, "POST", path+"/definition", "{"+source+definition, headers); got.Code != 400 {
			t.Fatal(got.Code, got.Body)
		}
	}
	if got := request(h, "POST", path+"/definition", `{"owner":"core"`+definition, headers); got.Code != 200 {
		t.Fatal(got.Code, got.Body)
	}
	if got := request(h, "POST", path+"/definition", `{"plugin":"third-party"`+definition, headers); got.Code != 409 {
		t.Fatal(got.Code, got.Body)
	}
	if got := request(h, "GET", path, "", headers); got.Code != 200 || !strings.Contains(got.Body.String(), `"status":"not-installed"`) {
		t.Fatal(got.Code, got.Body)
	}
}

func TestAllMachineRoutesRequireBearerAuthentication(t *testing.T) {
	o, m := fixture(t, func(context.Context, *tasks.Progress) error { t.Fatal("unauthorized work launched"); return nil })
	h := New(o)
	for _, path := range []string{"/health", "/sync", "/info", "/services", "/services/catalog", "/services/mosquitto", "/services/mosquitto/logs", "/tasks", "/tasks/unknown", "/session", "/unknown"} {
		for _, authorization := range []string{"", "Basic " + testKey, "Bearer wrong", "Bearer " + testKey + " ", "bearer " + testKey} {
			w := request(h, "GET", "/api/v1"+path+"?api_key="+testKey, "", map[string]string{"Authorization": authorization, "X-Jeehost-CSRF": testKey})
			if w.Code != 401 || !strings.Contains(w.Header().Get("WWW-Authenticate"), "Bearer") || strings.Contains(w.Body.String(), testKey) {
				t.Fatal(path, w.Code, w.Body)
			}
		}
	}
	r := httptest.NewRequest("GET", "http://127.0.0.1:82/api/v1/info", nil)
	r.Header.Add("Authorization", "Bearer "+testKey)
	r.Header.Add("Authorization", "Bearer "+testKey)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 401 {
		t.Fatal("multiple credentials accepted")
	}
	for _, headers := range []map[string]string{{"Authorization": "Bearer " + testKey, "Origin": "http://localhost"}, {"Authorization": "Bearer " + testKey, "Sec-Fetch-Site": "same-origin"}} {
		if w := request(h, "GET", "/api/v1/info", "", headers); w.Code != 403 {
			t.Fatal(w.Code, w.Body)
		}
	}
	items, _ := m.List()
	if len(items) != 0 {
		t.Fatal("unauthorized task created")
	}
}

func TestMachineContractAndServiceScope(t *testing.T) {
	o, m := fixture(t, func(context.Context, *tasks.Progress) error { t.Fatal("invalid work launched"); return nil })
	h := New(o)
	headers := map[string]string{"Authorization": "Bearer " + testKey}
	for _, tc := range []struct {
		method, path, body string
		status             int
	}{
		{"GET", "/health", "", 200}, {"GET", "/info", "", 200}, {"GET", "/services/catalog", "", 200}, {"GET", "/services", "", 200}, {"GET", "/services/mosquitto", "", 200}, {"GET", "/services/mosquitto/logs", "", 200}, {"GET", "/tasks", "", 200},
		{"GET", "/tasks/missing", "", 404}, {"GET", "/services/unknown", "", 404}, {"POST", "/services/unknown/actions/start", "{}", 404},
		{"POST", "/services/mosquitto/actions/shell", "{}", 400}, {"POST", "/services/mosquitto/actions/update", "{}", 400}, {"POST", "/services/mosquitto/actions/remove", "{}", 400}, {"POST", "/services/mosquitto/actions/recreate", "{}", 400},
		{"POST", "/services/mosquitto/actions/start", `{"image":"evil"}`, 400}, {"POST", "/services/mosquitto/actions/start", "null", 400}, {"POST", "/services/mosquitto/actions/start", "{} {}", 400}, {"POST", "/services/mosquitto/actions/start", `{"confirm":` + strings.Repeat(" ", 256<<10) + `true}`, 400},
		{"POST", "/services", `{"type":"unknown"}`, 404}, {"POST", "/services", `{"type":"mosquitto","mounts":[]}`, 400},
		{"GET", "/services/mosquitto/actions/start", "", 405}, {"DELETE", "/services/mosquitto", "", 405}, {"POST", "/instance/stop", "{}", 404}, {"POST", "/reset", "{}", 404}, {"GET", "/session", "", 404},
	} {
		w := request(h, tc.method, "/api/v1"+tc.path, tc.body, headers)
		if w.Code != tc.status || !json.Valid(w.Body.Bytes()) {
			t.Fatal(tc, w.Code, w.Body)
		}
		if tc.status >= 400 && !strings.Contains(w.Body.String(), `"code"`) {
			t.Fatal("unstable error contract", w.Body)
		}
		if strings.Contains(w.Body.String(), testKey) || strings.Contains(w.Body.String(), `"Work"`) {
			t.Fatal("credential or implementation leaked")
		}
	}
	w := request(h, "POST", "/api/v1/services/mosquitto/actions/start", "{}", map[string]string{"Authorization": "Bearer " + testKey, "Content-Type": "text/plain"})
	if w.Code != 415 {
		t.Fatal(w.Code, w.Body)
	}
	o.Snapshot = func() Snapshot { return Snapshot{Observation: true} }
	if w = request(New(o), "POST", "/api/v1/services", `{"type":"mosquitto"}`, headers); w.Code != 409 {
		t.Fatal(w.Code, w.Body)
	}
	items, _ := m.List()
	if len(items) != 0 {
		t.Fatal("invalid request created tasks")
	}
}

func TestAcceptedOperationsSurviveDisconnectAndSerializeWithOtherTasks(t *testing.T) {
	contexts := make(chan context.Context, 1)
	release := make(chan struct{})
	o, m := fixture(t, func(ctx context.Context, p *tasks.Progress) error { contexts <- ctx; <-release; return ctx.Err() })
	t.Cleanup(func() {
		close(release)
		m.Wait()
		items, err := m.List()
		if err != nil || len(items) != 1 || items[0].Status != "succeeded" {
			t.Error("accepted task did not complete", err)
		}
	})
	h := New(o)
	server := httptest.NewServer(h)
	defer server.Close()
	requestCtx, cancelRequest := context.WithCancel(context.Background())
	defer cancelRequest()
	req, _ := http.NewRequestWithContext(requestCtx, "POST", server.URL+"/api/v1/services", strings.NewReader(`{"type":"mosquitto"}`))
	req.Header.Set("Authorization", "Bearer "+testKey)
	req.Header.Set("Content-Type", "application/json")
	res, err := server.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	payload, _ := io.ReadAll(res.Body)
	res.Body.Close()
	cancelRequest()
	if res.StatusCode != 202 {
		t.Fatal(res.StatusCode, string(payload))
	}
	var accepted tasks.Task
	if err = json.Unmarshal(payload, &accepted); err != nil {
		t.Fatal(err)
	}
	if res.Header.Get("Location") != "/api/v1/tasks/"+accepted.ID {
		t.Fatal("missing task location")
	}
	workerCtx := <-contexts
	if requestCtx.Err() == nil || workerCtx.Err() != nil {
		t.Fatal("worker inherited canceled request context")
	}
	headers := map[string]string{"Authorization": "Bearer " + testKey}
	if w := request(h, "GET", "/api/v1/tasks/"+accepted.ID, "", headers); w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	if w := request(h, "POST", "/api/v1/services/mosquitto/actions/start", "{}", headers); w.Code != 409 || !strings.Contains(w.Body.String(), `"busy"`) {
		t.Fatal(w.Code, w.Body)
	}
}

func TestManifestParametersShareValidationAndReachServiceWork(t *testing.T) {
	root := t.TempDir()
	manager := tasks.New(filepath.Join(root, "state"), filepath.Join(root, "run"))
	deployment := deploy.New(manager, "")
	deployment.ServiceCatalogPath = filepath.Join(root, "catalog")
	received := make(chan deploy.ServiceRequest, 1)
	services := deployment.Services()
	for i := range services {
		if services[i].ID == "redis" {
			prepare := services[i].Prepare
			services[i].Prepare = func(action string, r deploy.ServiceRequest) (tasks.Work, error) {
				if _, err := prepare(action, r); err != nil {
					return nil, err
				}
				return func(context.Context, *tasks.Progress) error { received <- r; return nil }, nil
			}
		}
	}
	h := New(Options{Context: context.Background(), Tasks: manager, Authenticate: func(key string) bool { return key == testKey }, Snapshot: func() Snapshot { return Snapshot{} }, Services: func() []deploy.ServiceDefinition { return services }})
	headers := map[string]string{"Authorization": "Bearer " + testKey}
	for _, tc := range []struct {
		path, body string
		code       int
	}{
		{"/services", `{"type":"redis","parameters":{"port":"0"}}`, 400},
		{"/services", `{"type":"redis","parameters":{"port":6380}}`, 400},
		{"/services", `{"type":"redis","parameters":{"unknown":"6380"}}`, 400},
		{"/services", `{"type":"redis","versions":{"other":"7"}}`, 400},
		{"/services", `{"type":"redis","version":"evil.io/redis:7"}`, 400},
		{"/services/redis/actions/configure", `{"parameters":{"port":"6380"}}`, 400},
		{"/services/redis/actions/start", `{"parameters":{"port":"6380"}}`, 400},
		{"/services/redis/actions/revert", `{"confirm":true,"container":"wrong","image":"sha256:abc"}`, 400},
		{"/services", `{"type":"redis","command":["shell"]}`, 400},
		{"/services", `{"type":"redis","ports":{"other":[]}}`, 400},
		{"/services", `{"type":"redis","ports":{"redis":[{"host":"6380","container":0}]}}`, 400},
		{"/services", `{"type":"redis","ports":{"redis":[{"host":"6380","container":6379,"protocol":"sctp"}]}}`, 400},
		{"/services/redis/actions/start", `{"ports":{"redis":[]}}`, 400},
	} {
		w := request(h, "POST", "/api/v1"+tc.path, tc.body, headers)
		if w.Code != tc.code {
			t.Fatal(tc, w.Code, w.Body)
		}
	}
	if list, _ := manager.List(); len(list) != 0 {
		t.Fatal("invalid requests created tasks")
	}
	w := request(h, "POST", "/api/v1/services", `{"type":"redis","parameters":{"port":"6380"},"version":"7.4"}`, headers)
	if w.Code != 202 {
		t.Fatal(w.Code, w.Body)
	}
	manager.Wait()
	r := <-received
	if r.Parameters["port"] != "6380" || r.Version != "7.4" {
		t.Fatal(r)
	}
	w = request(h, "POST", "/api/v1/services/redis/actions/configure", `{"confirm":true,"ports":{"redis":[{"host":"6381","container":6379,"protocol":"udp","address":"0.0.0.0"}]}}`, headers)
	if w.Code != 202 {
		t.Fatal(w.Code, w.Body)
	}
	manager.Wait()
	r = <-received
	if len(r.Ports["redis"]) != 1 || r.Ports["redis"][0].Container != 6379 || r.Ports["redis"][0].Host != "6381" || r.Ports["redis"][0].Protocol != "udp" {
		t.Fatal(r)
	}
	w = request(h, "GET", "/api/v1/services/catalog", "", headers)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"parameters"`) || strings.Contains(w.Body.String(), `"Prepare"`) {
		t.Fatal(w.Code, w.Body)
	}
}

func TestServiceStatusIgnoresTelemetryAfterCompletedOperations(t *testing.T) {
	var installed, stopped atomic.Bool
	o, manager := fixture(t, nil)
	o.Snapshot = func() Snapshot {
		// No browser is visiting Jeehost: telemetry still says not installed.
		return Snapshot{Services: []deploy.ServiceStatus{{ID: "mosquitto", Status: "not-installed"}}}
	}
	o.Services = func() []deploy.ServiceDefinition {
		return []deploy.ServiceDefinition{{
			ID: "mosquitto", Actions: []string{"install", "stop"},
			Status: func(ctx context.Context) deploy.ServiceStatus {
				if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) > 5*time.Second {
					t.Error("unbounded live observation")
				}
				status := "not-installed"
				if installed.Load() {
					status = "running"
					if stopped.Load() {
						status = "exited"
					}
				}
				return deploy.ServiceStatus{ID: "mosquitto", Installed: installed.Load(), Status: status}
			},
			Work: func(action string) tasks.Work {
				return func(context.Context, *tasks.Progress) error {
					installed.Store(true)
					stopped.Store(action == "stop")
					return nil
				}
			},
		}}
	}
	h := New(o)
	headers := map[string]string{"Authorization": "Bearer " + testKey}
	for _, action := range []string{"install", "stop"} {
		w := request(h, "POST", "/api/v1/services/mosquitto/actions/"+action, "{}", headers)
		if w.Code != 202 {
			t.Fatal(w.Code, w.Body)
		}
		manager.Wait()
		w = request(h, "GET", "/api/v1/services/mosquitto", "", headers)
		var status deploy.ServiceStatus
		if err := json.Unmarshal(w.Body.Bytes(), &status); err != nil {
			t.Fatal(err)
		}
		want := "running"
		if action == "stop" {
			want = "exited"
		}
		if w.Code != 200 || !status.Installed || status.Status != want {
			t.Fatal("completed operation hidden by telemetry", w.Code, w.Body)
		}
	}
}

func TestServiceStatusDoesNotFallBackToCachedObservation(t *testing.T) {
	o, _ := fixture(t, nil)
	headers := map[string]string{"Authorization": "Bearer " + testKey}
	for _, status := range []deploy.ServiceStatus{
		{ID: "mosquitto", Status: "busy", ObservationBusy: true},
		{ID: "mosquitto", Status: "unavailable", Error: "Docker unavailable"},
		{ID: "mosquitto", Status: "not-installed", Removed: true},
	} {
		o.Services = func() []deploy.ServiceDefinition {
			return []deploy.ServiceDefinition{{ID: "mosquitto", Status: func(context.Context) deploy.ServiceStatus { return status }}}
		}
		w := request(New(o), "GET", "/api/v1/services/mosquitto", "", headers)
		var got deploy.ServiceStatus
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		if w.Code != 200 || got.Status != status.Status || got.ObservationBusy != status.ObservationBusy || got.Removed != status.Removed {
			t.Fatal("live state replaced by cached running state", w.Code, w.Body)
		}
	}
	o.Services = func() []deploy.ServiceDefinition { return []deploy.ServiceDefinition{{ID: "mosquitto"}} }
	w := request(New(o), "GET", "/api/v1/services/mosquitto", "", headers)
	if w.Code != 503 {
		t.Fatal("missing observer replaced by cached state", w.Code, w.Body)
	}
}

func TestServiceStatusPreservesRequestCancellation(t *testing.T) {
	o, _ := fixture(t, nil)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	called := false
	o.Services = func() []deploy.ServiceDefinition {
		return []deploy.ServiceDefinition{{ID: "mosquitto", Status: func(ctx context.Context) deploy.ServiceStatus {
			called = true
			if ctx.Err() != context.Canceled {
				t.Error("observation detached from request")
			}
			return deploy.ServiceStatus{ID: "mosquitto", Status: "unavailable"}
		}}}
	}
	r := httptest.NewRequest("GET", "http://127.0.0.1:82/api/v1/services/mosquitto", nil).WithContext(ctx)
	r.Header.Set("Authorization", "Bearer "+testKey)
	New(o).ServeHTTP(httptest.NewRecorder(), r)
	if !called {
		t.Fatal("live observer not called")
	}
}

func TestManagementProjectsOnlyImageAndServiceSettings(t *testing.T) {
	o, _ := fixture(t, nil)
	o.Installation = &deploy.Manager{StatePath: filepath.Join(t.TempDir(), "jeedom.json")}
	o.ManagementWebPort = 81
	cpu, idleCPU, memory := 8.2, 0.0, uint64(42)
	resources := &docker.Resources{CPUPercent: &cpu, MemoryBytes: &memory, MemoryLimitBytes: 12345}
	idleResources := &docker.Resources{CPUPercent: &idleCPU, MemoryBytes: &memory}
	o.Snapshot = func() Snapshot {
		return Snapshot{Jeedom: deploy.Report{Enabled: true, InstanceStatus: "healthy", ContainerStatus: "running",
			CoreVersion: "private-core-version", ImageVersion: "2026.11.3",
			Resources: resources, Disk: &deploy.DiskResources{Bytes: 256},
			State: &deploy.State{Phase: "ready", Settings: deploy.Settings{Image: "ghcr.io/jeedom/core:latest"},
				PinnedImage: "ghcr.io/jeedom/core@sha256:current"}},
			Services: []deploy.ServiceStatus{
				{ID: "redis", Installed: true, Status: "exited", Parameters: map[string]string{"password": "private-secret"}, Resources: resources, Disk: &deploy.DiskResources{}},
				{ID: "lns", Installed: true, Status: "running", Containers: []deploy.ServiceContainerStatus{
					{Status: "running", Resources: resources}, {Status: "running", Resources: idleResources},
				}},
			}}
	}
	o.Services = func() []deploy.ServiceDefinition {
		return []deploy.ServiceDefinition{
			{ID: "redis", Name: "Redis", Definition: &deploy.ServiceManifest{
				Parameters: []deploy.ServiceParameter{{ID: "private-parameter", Hidden: true}},
				Containers: []deploy.ServiceContainer{{Environment: map[string]string{"PASSWORD": "private-secret"}}},
			}, Actions: []string{"restart"}},
			{ID: "lns", Name: "LNS", Definition: &deploy.ServiceManifest{}, Actions: []string{"restart"}},
		}
	}
	h := New(o)
	headers := map[string]string{"Authorization": "Bearer " + testKey}
	w := request(h, "GET", "/api/v1/management", "", headers)
	if w.Code != 200 || strings.Contains(w.Body.String(), "private-") || strings.Contains(w.Body.String(), "memory_limit_bytes") {
		t.Fatal(w.Code, w.Body)
	}
	for _, want := range []string{`"version":"2026.11.3"`, `"can_restart":true`, `"check_interval_hours":6`, `"stable_hours":48`, `"web_port":81`} {
		if !strings.Contains(w.Body.String(), want) {
			t.Fatal(want, w.Body)
		}
	}
	var response struct {
		Image    managedImage     `json:"image"`
		Services []managedService `json:"services"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	image, stopped, stack := response.Image.Resources, response.Services[0].Resources, response.Services[1].Resources
	if image.CPU == nil || *image.CPU != cpu || image.Memory == nil || *image.Memory != memory || image.Disk == nil || *image.Disk != 256 {
		t.Fatalf("Jeedom measures: %s", w.Body)
	}
	if stopped == nil || stopped.CPU != nil || stopped.Memory != nil || stopped.Disk == nil || *stopped.Disk != 0 {
		t.Fatalf("stopped service measures: %s", w.Body)
	}
	if stack == nil || stack.CPU == nil || *stack.CPU != cpu || stack.Memory == nil || *stack.Memory != 2*memory || stack.Disk != nil {
		t.Fatalf("multi-container service measures: %s", w.Body)
	}
	for _, tc := range []struct {
		path string
		body string
		want int
	}{
		{"/image/stop", "{}", 404},
		{"/image/revert", `{"confirm":true}`, 400},
		{"/image/update", `{"strategy":"restore","confirm":true}`, 400},
		{"/services/redis/policy", `{"enabled":true,"time":"03:00"}`, 400},
		{"/services/redis/policy", `{"enabled":true,"time":"03:00","stable_hours":-1}`, 400},
	} {
		w := request(h, "POST", "/api/v1/management"+tc.path, tc.body, headers)
		if w.Code != tc.want {
			t.Fatal(tc.path, w.Code, w.Body)
		}
	}
	if w := request(h, "GET", "/api/v1/management", "", nil); w.Code != 401 {
		t.Fatal(w.Code, w.Body)
	}
}

func TestManagementDockerInventoryExposesOnlyObservedContainers(t *testing.T) {
	o, _ := fixture(t, nil)
	o.Installation = &deploy.Manager{StatePath: filepath.Join(t.TempDir(), "jeedom.json")}
	id := strings.Repeat("a", 64)
	cpu, memory := 0.5, uint64(1024)
	o.Snapshot = func() Snapshot {
		return Snapshot{Docker: deploy.ExternalReport{
			Containers: []deploy.ExternalContainer{
				{ID: id, Name: "zigbee", Status: "running", ProjectID: "project", Revision: "private-revision", Actions: []string{"remove"},
					Resources: &docker.Resources{CPUPercent: &cpu, MemoryBytes: &memory}, Disk: &deploy.DiskResources{Bytes: 4096}},
				{ID: strings.Repeat("c", 64), Name: "offline", Status: "exited", Disk: &deploy.DiskResources{}},
			},
			Projects: []deploy.ExternalProject{{ID: "project", Name: "maison"}},
		}}
	}
	h := New(o)
	headers := map[string]string{"Authorization": "Bearer " + testKey}
	w := request(h, "GET", "/api/v1/management", "", headers)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"project_id":"project"`) || strings.Contains(w.Body.String(), "private-revision") || strings.Contains(w.Body.String(), "remove") {
		t.Fatal(w.Code, w.Body)
	}
	for _, want := range []string{
		`"resources":{"cpu_percent":0.5,"memory_bytes":1024,"disk_bytes":4096}`,
		`"resources":{"cpu_percent":null,"memory_bytes":null,"disk_bytes":0}`,
	} {
		if !strings.Contains(w.Body.String(), want) {
			t.Fatal(w.Body)
		}
	}
	for _, path := range []string{"/api/v1/info", "/api/v1/management/docker/" + strings.Repeat("b", 64) + "/logs"} {
		w = request(h, "GET", path, "", headers)
		if strings.Contains(w.Body.String(), id) || (strings.HasSuffix(path, "/logs") && w.Code != 404) {
			t.Fatal(w.Code, w.Body)
		}
	}
	w = request(h, "GET", "/api/v1/management/docker/"+id+"/logs", "", nil)
	if w.Code != 401 {
		t.Fatal(w.Code, w.Body)
	}
}

func TestManagementReportsAvailableImageUpdates(t *testing.T) {
	o, _ := fixture(t, nil)
	root := t.TempDir()
	o.Installation = &deploy.Manager{StatePath: filepath.Join(root, "jeedom.json")}
	revision, stale := strings.Repeat("a", 64), strings.Repeat("b", 64)
	reference := "docker.io/library/eclipse-mosquitto:2.0"
	container := deploy.ServiceContainer{ID: "broker", Image: reference}
	member := deploy.ServiceMember{Key: "broker", Reference: reference, ContainerID: strings.Repeat("e", 64),
		ImageID: "sha256:" + revision, PinnedImage: "docker.io/library/eclipse-mosquitto@sha256:" + revision}
	broker := deploy.ServiceState{SchemaVersion: 1, ID: strings.Repeat("c", 32), Current: deploy.ServicePlan{
		Definition: deploy.ServiceManifest{SchemaVersion: 1, ID: "mosquitto", Name: "Mosquitto", Containers: []deploy.ServiceContainer{container}},
		Parameters: map[string]string{}, Members: []deploy.ServiceMember{member},
	}}
	if err := atomicfile.WriteJSON(filepath.Join(root, "services", "mosquitto.json"), broker); err != nil {
		t.Fatal(err)
	}
	checks := map[string]any{"schema_version": 1, "targets": map[string]deploy.ImageUpdateCheck{
		"service:mosquitto": {Identity: broker.ID + ":" + member.ContainerID, Status: "available"},
		"docker:standalone": {Identity: revision, Status: "available"},
		"docker:recreated":  {Identity: stale, Status: "available"},
		"docker:member":     {Identity: revision, Status: "available"},
		"compose:maison":    {Identity: revision, Status: "available"},
	}}
	if err := atomicfile.WriteJSON(filepath.Join(root, "container-image-checks.json"), checks); err != nil {
		t.Fatal(err)
	}
	o.Services = func() []deploy.ServiceDefinition {
		return []deploy.ServiceDefinition{{ID: "mosquitto", Name: "Mosquitto", Definition: &deploy.ServiceManifest{}, Actions: []string{"update"}}}
	}
	o.Snapshot = func() Snapshot {
		return Snapshot{
			Services: []deploy.ServiceStatus{{ID: "mosquitto", Installed: true}},
			Docker: deploy.ExternalReport{
				Containers: []deploy.ExternalContainer{
					{ID: "standalone", Name: "standalone", Revision: revision},
					{ID: "recreated", Name: "recreated", Revision: revision, Actions: []string{"update"}},
					{ID: "member", Name: "member", ProjectID: "project", Revision: revision},
				},
				Projects: []deploy.ExternalProject{{ID: "project", Name: "maison", Revision: revision}},
			},
		}
	}
	w := request(New(o), "GET", "/api/v1/management", "", map[string]string{"Authorization": "Bearer " + testKey})
	var response struct {
		Services []managedService `json:"services"`
		Docker   managedDocker    `json:"docker"`
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &response) != nil ||
		len(response.Services) != 1 || len(response.Docker.Containers) != 3 || len(response.Docker.Projects) != 1 {
		t.Fatal(w.Code, w.Body)
	}
	containers := response.Docker.Containers
	if !response.Services[0].ImageUpdateAvailable || !containers[0].ImageUpdateAvailable ||
		containers[1].ImageUpdateAvailable || containers[2].ImageUpdateAvailable || !response.Docker.Projects[0].ImageUpdateAvailable {
		t.Fatalf("unexpected image update availability: %s", w.Body)
	}
}

func TestManagementServiceImageUpdateRequiresConfirmation(t *testing.T) {
	o, m := fixture(t, nil)
	o.Installation = &deploy.Manager{StatePath: filepath.Join(t.TempDir(), "jeedom.json")}
	o.Snapshot = func() Snapshot { return Snapshot{Jeedom: deploy.Report{Enabled: true}} }
	o.Services = func() []deploy.ServiceDefinition {
		return []deploy.ServiceDefinition{{
			ID: "mosquitto", Actions: []string{"update"}, Definition: &deploy.ServiceManifest{},
			Prepare: func(action string, payload deploy.ServiceRequest) (tasks.Work, error) {
				if action != "update" || !payload.Confirm {
					t.Fatal(action, payload)
				}
				return func(context.Context, *tasks.Progress) error { return nil }, nil
			},
		}}
	}
	h := New(o)
	headers := map[string]string{"Authorization": "Bearer " + testKey}
	path := "/api/v1/management/services/mosquitto/update"
	if w := request(h, "POST", path, "{}", headers); w.Code != 400 {
		t.Fatal(w.Code, w.Body)
	}
	w := request(h, "POST", path, `{"confirm":true}`, headers)
	m.Wait()
	if w.Code != 202 || !strings.Contains(w.Body.String(), "managed-service:mosquitto:update") {
		t.Fatal(w.Code, w.Body)
	}
}

func TestManagementDockerActionsRequireCurrentObservedCapability(t *testing.T) {
	o, m := fixture(t, nil)
	o.Installation = &deploy.Manager{StatePath: filepath.Join(t.TempDir(), "jeedom.json"), Reason: "fixture: no Docker mutations"}
	id, revision := strings.Repeat("a", 64), strings.Repeat("c", 64)
	project := "project-" + strings.Repeat("b", 64)
	o.Snapshot = func() Snapshot {
		return Snapshot{Jeedom: deploy.Report{Enabled: true}, Docker: deploy.ExternalReport{
			Containers: []deploy.ExternalContainer{{ID: id, Name: "zigbee", Revision: revision, Actions: []string{"restart", "remove"}}},
			Projects:   []deploy.ExternalProject{{ID: project, Name: "maison", Revision: revision, Actions: []string{"update"}}},
		}}
	}
	h := New(o)
	headers := map[string]string{"Authorization": "Bearer " + testKey}
	payload := `{"revision":"` + revision + `","confirm":true}`
	for _, tc := range []struct {
		path string
		body string
		code int
	}{
		{id + "/update", payload, 409},
		{id + "/remove", payload, 404},
		{id + "/restart", `{"revision":"` + strings.Repeat("d", 64) + `"}`, 409},
		{project + "/update", `{"revision":"` + revision + `"}`, 400},
		{strings.Repeat("e", 64) + "/restart", payload, 404},
		{id + "/restart", payload, 202},
		{project + "/update", payload, 202},
	} {
		w := request(h, "POST", "/api/v1/management/docker/"+tc.path, tc.body, headers)
		m.Wait()
		if w.Code != tc.code {
			t.Fatalf("%s: got %d, want %d: %s", tc.path, w.Code, tc.code, w.Body)
		}
		if tc.code == 202 && !strings.Contains(w.Body.String(), "managed-docker:"+strings.Split(tc.path, "/")[1]) {
			t.Fatal(w.Body)
		}
	}
}

func TestManagementDockerPoliciesUseOnlyEligibleObservedTargets(t *testing.T) {
	o, m := fixture(t, nil)
	root := t.TempDir()
	o.Installation = &deploy.Manager{StatePath: filepath.Join(root, "jeedom.json"), Reason: "fixture: no Docker mutations"}
	if err := os.WriteFile(filepath.Join(root, "container-image-policies.json"), []byte(`{"schema_version":1,"targets":{"docker:redis":{"enabled":true,"time":"04:30","stable_hours":72}}}`), 0600); err != nil {
		t.Fatal(err)
	}
	id, member, readOnly, revision := strings.Repeat("a", 64), strings.Repeat("b", 64), strings.Repeat("c", 64), strings.Repeat("d", 64)
	project := "project-" + strings.Repeat("e", 64)
	o.Snapshot = func() Snapshot {
		return Snapshot{Jeedom: deploy.Report{Enabled: true}, Docker: deploy.ExternalReport{
			Containers: []deploy.ExternalContainer{
				{ID: id, Name: "redis", Revision: revision, Actions: []string{"update"}},
				{ID: member, Name: "zigbee", ProjectID: project, Revision: revision, Actions: []string{"update"}},
				{ID: readOnly, Name: "readonly", Revision: revision, Actions: []string{"restart"}},
			},
			Projects: []deploy.ExternalProject{{ID: project, Name: "maison", Revision: revision, Actions: []string{"update"}}},
		}}
	}
	h := New(o)
	headers := map[string]string{"Authorization": "Bearer " + testKey}
	w := request(h, "GET", "/api/v1/management", "", headers)
	var result struct{ Docker managedDocker }
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &result) != nil || len(result.Docker.Containers) != 3 || len(result.Docker.Projects) != 1 {
		t.Fatal(w.Code, w.Body)
	}
	p := result.Docker.Containers[0].Policy
	if p == nil || *p != (deploy.ImageUpdatePolicy{Enabled: true, Time: "04:30", StableHours: 72}) || result.Docker.Containers[1].Policy != nil || result.Docker.Containers[2].Policy != nil {
		t.Fatal(w.Body)
	}
	p = result.Docker.Projects[0].Policy
	if p == nil || *p != deploy.DefaultImageUpdatePolicy() {
		t.Fatal(w.Body)
	}
	payload := `{"revision":"` + revision + `","enabled":false,"time":"03:00","stable_hours":0}`
	for _, tc := range []struct {
		id, body string
		code     int
	}{
		{id, strings.Replace(payload, revision, strings.Repeat("f", 64), 1), 409},
		{id, strings.Replace(payload, `,"enabled":false`, "", 1), 400},
		{id, strings.Replace(payload, `,"stable_hours":0`, `,"stable_hours":8761`, 1), 400},
		{member, payload, 409},
		{readOnly, payload, 409},
		{id, payload, 202},
		{project, payload, 202},
	} {
		w := request(h, "POST", "/api/v1/management/docker/"+tc.id+"/policy", tc.body, headers)
		m.Wait()
		if w.Code != tc.code || (tc.code == 202 && !strings.Contains(w.Body.String(), "managed-docker:policy")) {
			t.Fatalf("%s: got %d, want %d: %s", tc.id, w.Code, tc.code, w.Body)
		}
	}
}

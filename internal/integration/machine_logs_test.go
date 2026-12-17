package integration

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeedom/jeehost/internal/deploy"
	"github.com/jeedom/jeehost/internal/host"
	"github.com/jeedom/jeehost/internal/logaccess"
	"github.com/jeedom/jeehost/internal/logs"
	"github.com/jeedom/jeehost/internal/service"
)

func TestMachineLogsUseCurrentCatalogAndBoundaries(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "run/systemd/system"), 0700); err != nil {
		t.Fatal(err)
	}
	read := func(context.Context, ...string) (logs.Snapshot, error) {
		return logs.Snapshot{Logs: "password=private-test\nmessage\n"}, nil
	}
	o, _ := fixture(t, nil)
	o.Logs = logaccess.New(logaccess.Catalog{
		Host: &host.Controller{Root: root, LogRun: read, LogExportRun: read},
	})
	h := New(o)
	headers := map[string]string{"Authorization": "Bearer " + testKey}
	w := request(h, "GET", "/api/v1/logs/sources", "", headers)
	var data struct{ Items []logaccess.Source }
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &data) != nil || len(data.Items) != len(host.JournalSources()) {
		t.Fatal(w.Code, w.Body)
	}
	for _, item := range data.Items {
		w := request(h, "GET", "/api/v1/logs/excerpt?source="+item.ID, "", headers)
		if w.Code != 200 || !strings.Contains(w.Body.String(), "message") || strings.Contains(w.Body.String(), "private-test") {
			t.Fatal(w.Code, w.Body)
		}
	}
	for _, check := range []struct {
		path string
		auth map[string]string
		code int
	}{
		{"/api/v1/logs/archive", nil, 401},
		{"/api/v1/logs/sources", map[string]string{"Authorization": "Bearer " + testKey, "Origin": "http://localhost"}, 403},
		{"/api/v1/logs/excerpt?source=%2Fetc%2Fshadow", headers, 404},
		{"/api/v1/logs/excerpt?source=container:" + strings.Repeat("a", 64), headers, 404},
	} {
		if w := request(h, "GET", check.path, "", check.auth); w.Code != check.code {
			t.Fatal(check, w.Code, w.Body)
		}
	}
	w = request(h, "GET", "/api/v1/logs/archive", "", headers)
	z, err := zip.NewReader(bytes.NewReader(w.Body.Bytes()), int64(w.Body.Len()))
	if w.Code != 200 || err != nil || len(z.File) == 0 || w.Header().Get("Content-Type") != "application/zip" {
		t.Fatal(w.Code, err)
	}

	discovered := false
	o.Logs.Installation = &deploy.Manager{}
	o.Snapshot = func() Snapshot {
		if !discovered {
			return Snapshot{}
		}
		return Snapshot{Docker: deploy.ExternalReport{Containers: []deploy.ExternalContainer{
			{ID: strings.Repeat("b", 64), Name: "Nouveau service"},
		}}}
	}
	h = New(o)
	w = request(h, "GET", "/api/v1/logs/sources", "", headers)
	if strings.Contains(w.Body.String(), "Nouveau service") {
		t.Fatal(w.Body)
	}
	discovered = true
	w = request(h, "GET", "/api/v1/logs/sources", "", headers)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Nouveau service") {
		t.Fatal(w.Code, w.Body)
	}
}

type fakeDockerLogs struct{ text string }

func (f fakeDockerLogs) snapshot(before []string) (logs.Snapshot, error) {
	s := logs.Snapshot{Logs: f.text}
	if len(before) > 0 {
		s.PreviousCursor = "older"
	}
	return s, nil
}
func (f fakeDockerLogs) LogSnapshot(_ context.Context, _ string, before ...string) (logs.Snapshot, error) {
	return f.snapshot(before)
}
func (f fakeDockerLogs) ServiceLogSnapshot(_ context.Context, _, _ string, before ...string) (logs.Snapshot, error) {
	return f.snapshot(before)
}
func (f fakeDockerLogs) ExternalLogs(_ context.Context, _ string, before ...string) (logs.Snapshot, error) {
	return f.snapshot(before)
}

// Every machine log route masks what /logs/excerpt masks: any Jeedom plugin
// can read the API key and call them.
func TestMachineServiceAndDockerLogsAreRedactedAndBounded(t *testing.T) {
	const secretLog = "password=private-test\nmessage\n"
	id := strings.Repeat("c", 64)
	o, _ := fixture(t, nil)
	o.dockerLogReader = fakeDockerLogs{secretLog}
	o.Snapshot = func() Snapshot {
		return Snapshot{Services: []deploy.ServiceStatus{{ID: "redis", Status: "running"}}, Docker: deploy.ExternalReport{Containers: []deploy.ExternalContainer{{ID: id, Name: "tiers"}}}}
	}
	o.Services = func() []deploy.ServiceDefinition {
		return []deploy.ServiceDefinition{{ID: "redis", Actions: []string{"start"},
			Logs: func(context.Context) (string, error) { return secretLog, nil },
			ContainerLogs: func(context.Context, string) (logs.Snapshot, error) {
				return logs.Snapshot{Logs: secretLog}, nil
			}}}
	}
	o.Logs = logaccess.New(logaccess.Catalog{})
	h := New(o)
	headers := map[string]string{"Authorization": "Bearer " + testKey}
	paths := []string{
		"/api/v1/services/redis/logs",
		"/api/v1/services/redis/logs?container=server",
		"/api/v1/services/redis/logs?paged=1&before=cursor",
		"/api/v1/management/docker/" + id + "/logs",
		"/api/v1/management/docker/" + id + "/logs?paged=1&before=cursor",
	}
	for _, path := range paths {
		w := request(h, "GET", path, "", headers)
		if w.Code != 200 || !strings.Contains(w.Body.String(), "message") || strings.Contains(w.Body.String(), "private-test") {
			t.Fatal(path, w.Code, w.Body)
		}
	}
	// Non-paged reads take one of the shared reader slots as well.
	for range cap(o.Logs.Readers) {
		o.Logs.Readers <- struct{}{}
	}
	for _, path := range paths {
		if w := request(h, "GET", path, "", headers); w.Code != 429 {
			t.Fatal(path, w.Code, w.Body)
		}
	}
}

func TestMachineLogSnapshotBoundsRedactedPages(t *testing.T) {
	page := machineLogSnapshot(logs.Snapshot{Logs: strings.Repeat("x", logs.MaxBytes+1), PreviousCursor: "c"}, true)
	if !page.Truncated || page.PreviousCursor != "c" || len(page.Logs) > logs.MaxBytes {
		t.Fatal(page.Truncated, page.PreviousCursor, len(page.Logs))
	}
	tail := machineLogSnapshot(logs.Snapshot{Logs: "assword=private-test\nmessage\n", Truncated: true}, false)
	if strings.Contains(tail.Logs, "private-test") || !tail.Truncated || !strings.Contains(tail.Logs, "message") {
		t.Fatal(tail)
	}
}

type testJournal struct {
	settings service.JournalRetention
	verbose  bool
}

func (j *testJournal) SetVerbose(_ context.Context, enabled bool) error {
	j.verbose = enabled
	return nil
}

func (j *testJournal) Status(editable bool) (service.JournalRetentionStatus, error) {
	return service.JournalRetentionStatus{JournalRetention: j.settings, Editable: editable}, nil
}

func (j *testJournal) Save(_ context.Context, settings service.JournalRetention) error {
	j.settings = settings
	return nil
}

func TestMachineJournalRetention(t *testing.T) {
	const path = "/api/v1/logs/retention"
	auth := map[string]string{"Authorization": "Bearer " + testKey}
	options, _ := fixture(t, nil)
	options.Logs = logaccess.New(logaccess.Catalog{})
	h := New(options)
	if w := request(h, "GET", path, "", auth); w.Code != 404 {
		t.Fatal(w.Code, w.Body)
	}
	j := &testJournal{}
	options.Journal = j
	observation := false
	options.Snapshot = func() Snapshot { return Snapshot{Observation: observation} }
	h = New(options)
	w := request(h, "GET", "/api/v1/logs/sources", "", auth)
	var catalog struct {
		Supported bool `json:"retention_supported"`
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &catalog) != nil || !catalog.Supported {
		t.Fatal(w.Code, w.Body)
	}
	for _, tc := range []struct {
		body string
		auth map[string]string
		code int
	}{
		{`{"hours":36,"max_mib":137}`, nil, 401},
		{`{"hours":36,"max_mib":7}`, auth, 400},
		{`{"hours":169,"max_mib":137}`, auth, 400},
		{`{"hours":36,"max_mib":137,"editable":true}`, auth, 400},
		{`{"hours":36,"max_mib":137}`, auth, 200},
	} {
		if w := request(h, "POST", path, tc.body, tc.auth); w.Code != tc.code {
			t.Fatal(tc, w.Code, w.Body)
		}
	}
	for _, tc := range []struct {
		body string
		code int
	}{{"{}", 400}, {`{"enabled":true,"hours":2}`, 400}, {`{"enabled":true}`, 200}} {
		if w := request(h, "POST", path+"/verbose", tc.body, auth); w.Code != tc.code {
			t.Fatal(w.Code, w.Body)
		}
	}
	if !j.verbose {
		t.Fatal("verbose not enabled")
	}
	observation = true
	if w := request(h, "POST", path, `{"hours":168,"max_mib":128}`, auth); w.Code != 409 {
		t.Fatal(w.Code, w.Body)
	}
	w = request(h, "GET", path, "", auth)
	var saved service.JournalRetentionStatus
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &saved) != nil || saved.Hours != 36 || saved.MaxMiB != 137 || saved.Editable {
		t.Fatal(w.Code, w.Body)
	}
}

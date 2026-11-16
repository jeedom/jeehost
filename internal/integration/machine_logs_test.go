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

	"github.com/jeedom/jeego/internal/deploy"
	"github.com/jeedom/jeego/internal/host"
	"github.com/jeedom/jeego/internal/logaccess"
	"github.com/jeedom/jeego/internal/logs"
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

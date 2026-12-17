package web

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeedom/jeehost/internal/host"
	"github.com/jeedom/jeehost/internal/logs"
)

func TestDownloadLogsReturnsPrivateRedactedZipAndContinuesOnUnavailableSource(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "run/systemd/system"), 0700)
	c := &host.Controller{Root: root, LogExportRun: func(_ context.Context, args ...string) (logs.Snapshot, error) {
		if strings.Contains(strings.Join(args, " "), "--dmesg") {
			return logs.Snapshot{}, errors.New("unavailable")
		}
		return logs.Snapshot{Logs: "password=keep-private\ncontact@example.fr\nmessage\n"}, nil
	}}
	h, err := newTestHandler(t, Options{Host: c})
	if err != nil {
		t.Fatal(err)
	}
	for _, site := range []string{"", "cross-site"} {
		r := httptest.NewRequest("GET", "https://localhost/api/v1/logs/download", nil)
		r.Header.Set("Sec-Fetch-Site", site)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if site != "" {
			if w.Code != 403 {
				t.Fatal(w.Code)
			}
			continue
		}
		if w.Code != 200 || w.Header().Get("Content-Type") != "application/zip" || w.Header().Get("Cache-Control") != "no-store" || !strings.Contains(w.Header().Get("Content-Disposition"), "attachment;") {
			t.Fatal(w.Code, w.Header(), w.Body)
		}
		z, err := zip.NewReader(bytes.NewReader(w.Body.Bytes()), int64(w.Body.Len()))
		if err != nil {
			t.Fatal(err)
		}
		if len(z.File) != 5 {
			t.Fatal(len(z.File))
		}
		foundNetwork := false
		for _, file := range z.File {
			if file.Name == "hote/network.log" {
				foundNetwork = true
			}
			f, _ := file.Open()
			data, _ := io.ReadAll(f)
			f.Close()
			if bytes.Contains(data, []byte("keep-private")) || bytes.Contains(data, []byte("contact@example.fr")) {
				t.Fatal("raw secret in ZIP")
			}
		}
		if !foundNetwork {
			t.Fatal("network journal missing from archive")
		}
	}
}

func TestLogExportConcurrencyDoesNotBlockLiveLogsOrHealth(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "run/systemd/system"), 0700)
	started, release := make(chan struct{}), make(chan struct{})
	c := &host.Controller{Root: root, LogExportRun: func(ctx context.Context, _ ...string) (logs.Snapshot, error) {
		select {
		case <-started:
		default:
			close(started)
		}
		select {
		case <-release:
		case <-ctx.Done():
		}
		return logs.Snapshot{}, nil
	}, LogRun: func(context.Context, ...string) (logs.Snapshot, error) { return logs.Snapshot{}, nil }}
	h, err := newTestHandler(t, Options{Host: c})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "https://localhost/api/v1/logs/download", nil))
	}()
	defer func() { close(release); <-done }()
	<-started
	for _, tc := range []struct {
		path string
		code int
	}{{"/api/v1/logs/download", 429}, {"/api/v1/logs?source=jeehost", 200}, {"/api/v1/health", 200}} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", "https://localhost"+tc.path, nil))
		if w.Code != tc.code {
			t.Fatal(tc, w.Code)
		}
	}
}

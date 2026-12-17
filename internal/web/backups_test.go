package web

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeedom/jeehost/internal/deploy"
	"github.com/jeedom/jeehost/internal/docker"
	"github.com/jeedom/jeehost/internal/lock"
	"github.com/jeedom/jeehost/internal/tasks"
)

type backupEngine struct {
	deploy.Engine
	volume docker.Volume
}

func (*backupEngine) Negotiate(context.Context) (docker.Version, error)       { return docker.Version{}, nil }
func (e *backupEngine) Volume(context.Context, string) (docker.Volume, error) { return e.volume, nil }
func (*backupEngine) Container(context.Context, string) (docker.Container, error) {
	return docker.Container{}, docker.ErrNotFound
}
func (*backupEngine) Close() {}

type disconnectWriter struct {
	*httptest.ResponseRecorder
	lockPath string
	t        *testing.T
}

func (w disconnectWriter) Write(b []byte) (int, error) {
	l, err := lock.Acquire(w.lockPath)
	if !errors.Is(err, lock.ErrBusy) {
		if l != nil {
			l.Close()
		}
		w.t.Fatal("stream not locked", err)
	}
	return 0, io.ErrClosedPipe
}
func TestBackupHTTPStreamingRangesFailuresAndDisconnect(t *testing.T) {
	root := t.TempDir()
	tm := tasks.New(filepath.Join(root, "state"), filepath.Join(root, "run"))
	m := deploy.New(tm, "")
	s := deploy.State{SchemaVersion: 1, ID: strings.Repeat("a", 32), Settings: deploy.DefaultSettings(), Phase: "ready", PinnedImage: "ghcr.io/jeedom/core@sha256:" + strings.Repeat("b", 64), ImageID: "sha256:" + strings.Repeat("c", 64), ContainerID: strings.Repeat("d", 64), Mode: "auto", Desired: "stopped"}
	if err := deploy.SaveState(m.StatePath, s); err != nil {
		t.Fatal(err)
	}
	storage := filepath.Join(root, "custom-docker-data")
	os.MkdirAll(filepath.Join(storage, "backup"), 0700)
	name := "backup Jeedom é.tar.gz"
	data := strings.Repeat("data", 1000)
	path := filepath.Join(storage, "backup", name)
	os.WriteFile(path, []byte(data), 0600)
	e := &backupEngine{volume: docker.Volume{Name: deploy.HTMLVolume, Driver: "local", Mountpoint: storage, Labels: map[string]string{"io.jeehost.managed": "true", "io.jeehost.instance": s.ID, "io.jeehost.role": "html"}}}
	m.Engine = func() (deploy.Engine, error) { return e, nil }
	h, err := newTestHandler(t, Options{Tasks: tm, Installation: m, Snapshot: func() Status { return Status{} }})
	if err != nil {
		t.Fatal(err)
	}
	call := func(method, path, site, byteRange string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "http://localhost"+path, nil)
		r.Header.Set("Sec-Fetch-Site", site)
		r.Header.Set("Range", byteRange)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	w := call("GET", "/api/v1/backups", "", "")
	var report struct{ Backups []deploy.Backup }
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &report) != nil || len(report.Backups) != 1 {
		t.Fatal(w.Code, w.Body)
	}
	target := "/api/v1/backups/" + url.PathEscape(name) + "?revision=" + report.Backups[0].Revision
	w = call("GET", target, "", "")
	if w.Code != 200 || w.Body.String() != data || w.Header().Get("Content-Length") != "4000" || !strings.HasPrefix(w.Header().Get("Content-Disposition"), "attachment;") || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal(w.Code, w.Header(), w.Body.Len())
	}
	w = call("HEAD", target, "", "")
	if w.Code != 200 || w.Body.Len() != 0 || w.Header().Get("Content-Length") != "4000" {
		t.Fatal(w.Code, w.Body)
	}
	w = call("GET", target, "", "bytes=4-7")
	if w.Code != 206 || w.Body.String() != "data" {
		t.Fatal(w.Code, w.Body)
	}
	if w = call("GET", target, "cross-site", ""); w.Code != 403 {
		t.Fatal(w.Code)
	}
	if w = call("GET", "/api/v1/backups/..%2Fsecret.tar.gz?revision="+strings.Repeat("a", 64), "", ""); w.Code != 400 {
		t.Fatal(w.Code, w.Body)
	}
	if w = call("GET", "/api/v1/backups/config.php", "", ""); w.Code != 400 {
		t.Fatal(w.Code)
	}
	h.ServeHTTP(disconnectWriter{httptest.NewRecorder(), tm.LockPath, t}, httptest.NewRequest(http.MethodGet, "http://localhost"+target, nil))
	l, err := lock.Acquire(tm.LockPath)
	if err != nil {
		t.Fatal("disconnect leaked lock", err)
	}
	l.Close()
	os.WriteFile(path, []byte("replacement"), 0600)
	if w = call("GET", target, "", ""); w.Code != 409 || strings.Contains(w.Body.String(), storage) {
		t.Fatal(w.Code, w.Body)
	}
	os.Remove(path)
	if w = call("GET", target, "", ""); w.Code != 404 {
		t.Fatal(w.Code)
	}
	if w = call("GET", "/api/v1/backups", "", ""); w.Code != 200 || !strings.Contains(w.Body.String(), `"backups":[]`) {
		t.Fatal(w.Code, w.Body)
	}
	os.Remove(filepath.Join(storage, "backup"))
	os.Symlink(root, filepath.Join(storage, "backup"))
	if w = call("GET", "/api/v1/backups", "", ""); w.Code != 503 {
		t.Fatal(w.Code, w.Body)
	}
}

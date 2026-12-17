package deploy

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/jeedom/jeehost/internal/lock"
	"github.com/jeedom/jeehost/internal/logs"
)

type exportEngine struct {
	Engine
	manager *Manager
	calls   int
}

func (e *exportEngine) ExportLog(context.Context, string, bool) (logs.Snapshot, error) {
	e.calls++
	if l, err := lock.Acquire(e.manager.Tasks.LockPath); !errors.Is(err, lock.ErrBusy) {
		if l != nil {
			l.Close()
		}
		return logs.Snapshot{}, errors.New("export lost operation lock")
	}
	return logs.Snapshot{Logs: "container password=container-secret\n"}, nil
}

func TestExportIncludesJeedomFilesAndRejectsLinksAndSpecialFiles(t *testing.T) {
	m, f, root := localFixture(t)
	os.Mkdir(filepath.Join(root, "log"), 0700)
	putLocal(t, root, "log/http.error", "email=contact@example.fr\npassword=private-password\n")
	putLocal(t, root, "core/config/secret", "MUST-NOT-EXPORT")
	os.Symlink("../core/config/secret", filepath.Join(root, "log/symlink"))
	os.Link(filepath.Join(root, "core/config/secret"), filepath.Join(root, "log/hardlink"))
	syscall.Mkfifo(filepath.Join(root, "log/fifo"), 0600)
	os.Mkdir(filepath.Join(root, "log/directory"), 0700)
	var compressed bytes.Buffer
	gz := gzip.NewWriter(&compressed)
	io.WriteString(gz, "password=compressed-secret\nrecent\n")
	gz.Close()
	os.WriteFile(filepath.Join(root, "log/old.gz"), compressed.Bytes(), 0600)
	e := &exportEngine{Engine: f, manager: m}
	m.Engine = func() (Engine, error) { return e, nil }
	var out bytes.Buffer
	a := logs.NewArchive(&out)
	if err := m.ExportLogs(context.Background(), a); err != nil {
		t.Fatal(err)
	}
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	if e.calls != 1 {
		t.Fatal(e.calls)
	}
	z, err := zip.NewReader(bytes.NewReader(out.Bytes()), int64(out.Len()))
	if err != nil {
		t.Fatal(err)
	}
	text, files := "", 0
	for _, entry := range z.File {
		r, _ := entry.Open()
		data, _ := io.ReadAll(r)
		r.Close()
		text += string(data)
		if strings.HasSuffix(entry.Name, "http.error") || strings.HasSuffix(entry.Name, "old.log") {
			files++
		}
	}
	for _, secret := range []string{"contact@example.fr", "private-password", "compressed-secret", "container-secret", "MUST-NOT-EXPORT"} {
		if strings.Contains(text, secret) {
			t.Fatal("export contains private data", secret)
		}
	}
	if files != 2 || !strings.Contains(text, "recent") || !strings.Contains(text, "indisponible") {
		t.Fatal(files, text)
	}
	data, _ := os.ReadFile(filepath.Join(root, "log/http.error"))
	if !bytes.Contains(data, []byte("private-password")) {
		t.Fatal("original was changed")
	}
	l, err := lock.Acquire(m.Tasks.LockPath)
	if err != nil {
		t.Fatal("lock not released", err)
	}
	l.Close()
}

func TestExportRejectsSymlinkLogDirectoryAndForeignDeployment(t *testing.T) {
	for _, foreign := range []bool{false, true} {
		t.Run(map[bool]string{false: "directory-link", true: "foreign"}[foreign], func(t *testing.T) {
			m, f, root := localFixture(t)
			putLocal(t, root, "core/config/secret", "MUST-NOT-EXPORT")
			os.Symlink("core/config", filepath.Join(root, "log"))
			if foreign {
				f.container.Config.Labels["io.jeehost.instance"] = "foreign"
			}
			e := &exportEngine{Engine: f, manager: m}
			m.Engine = func() (Engine, error) { return e, nil }
			var out bytes.Buffer
			a := logs.NewArchive(&out)
			if err := m.ExportLogs(context.Background(), a); err != nil {
				t.Fatal(err)
			}
			if foreign && e.calls != 0 {
				t.Fatal("foreign container read")
			}
			a.Close()
			z, _ := zip.NewReader(bytes.NewReader(out.Bytes()), int64(out.Len()))
			for _, f := range z.File {
				r, _ := f.Open()
				data, _ := io.ReadAll(r)
				r.Close()
				if bytes.Contains(data, []byte("MUST-NOT-EXPORT")) {
					t.Fatal("configuration exposed")
				}
			}
		})
	}
}

func TestExportIncludesEveryManagedServiceContainer(t *testing.T) {
	m, e, d := catalogFixture(t)
	if err := runCatalog(m, d, "install", ServiceRequest{}); err != nil {
		t.Fatal(err)
	}
	reader := &exportEngine{Engine: e, manager: m}
	m.Engine = func() (Engine, error) { return reader, nil }
	var out bytes.Buffer
	a := logs.NewArchive(&out)
	if err := m.ExportLogs(context.Background(), a); err != nil {
		t.Fatal(err)
	}
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	if reader.calls != 2 {
		t.Fatal("multi-container service not fully exported", reader.calls)
	}
	z, _ := zip.NewReader(bytes.NewReader(out.Bytes()), int64(out.Len()))
	seen := map[string]bool{}
	for _, file := range z.File {
		seen[file.Name] = true
	}
	for _, name := range []string{"services/stack/jeehost-stack-db.log", "services/stack/jeehost-stack-app.log"} {
		if !seen[name] {
			t.Fatal(name, seen)
		}
	}
}

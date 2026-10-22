package deploy

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jeedom/jeego/internal/lock"
	"github.com/jeedom/jeego/internal/tasks"
)

func localFixture(t *testing.T) (*Manager, *fakeEngine, string) {
	t.Helper()
	m, f, _ := supervised(t)
	root := t.TempDir()
	v := f.volumes[HTMLVolume]
	v.Mountpoint = root
	f.volumes[HTMLVolume] = v
	for _, dir := range []string{"backup", "core/config"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0700); err != nil {
			t.Fatal(err)
		}
	}
	putLocal(t, root, "core/config/version", "4.6.2\n")
	return m, f, root
}
func putLocal(t *testing.T, root, name, data string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(root, name), []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
}
func TestLocalFilesWorkStoppedOrMissingAndCoreTracksInstalledVersion(t *testing.T) {
	m, f, root := localFixture(t)
	for _, status := range []string{"running", "stopped", "missing"} {
		if status == "stopped" {
			f.container.State.Running = false
			f.container.State.Status = "exited"
		}
		if status == "missing" {
			f.container = nil
		}
		putLocal(t, root, "core/config/version", "4.6.3-beta.1\n")
		r := m.Observe(context.Background())
		if r.CoreVersion != "4.6.3-beta.1" || r.CoreVersionError != "" {
			t.Fatal(status, r)
		}
		items, err := m.Backups(context.Background())
		if err != nil || len(items) != 0 {
			t.Fatal(items, err)
		}
	}
	for _, bad := range []string{"", "<?php echo '4.6.3';", strings.Repeat("4", 129), "4.6.3\nsecret", "latest"} {
		putLocal(t, root, "core/config/version", bad)
		if v, err := m.InstalledCore(context.Background()); err == nil || v != "" {
			t.Fatal(v, err)
		}
	}
}
func TestBackupListingSelectionAndLockLifetime(t *testing.T) {
	m, _, root := localFixture(t)
	putLocal(t, root, "backup/backup récent.tar.gz", "archive-data")
	putLocal(t, root, "backup/older.tar.gz", "old")
	old := time.Now().Add(-time.Hour)
	os.Chtimes(filepath.Join(root, "backup/older.tar.gz"), old, old)
	putLocal(t, root, "backup/config.php", "secret")
	putLocal(t, root, "backup/.hidden.tar.gz", "hidden")
	if err := os.Mkdir(filepath.Join(root, "backup/dir.tar.gz"), 0700); err != nil {
		t.Fatal(err)
	}
	items, err := m.Backups(context.Background())
	if err != nil || len(items) != 2 || items[0].Name != "backup récent.tar.gz" || items[0].Size != 12 {
		t.Fatal(items, err)
	}
	a, err := m.OpenBackup(context.Background(), items[0].Name, items[0].Revision)
	if err != nil {
		t.Fatal(err)
	}
	// A second reader is allowed; a real task (including reset) is refused.
	b, err := m.OpenBackup(context.Background(), items[0].Name, items[0].Revision)
	if err != nil {
		t.Fatal(err)
	}
	b.Close()
	if _, err = m.Tasks.Run(context.Background(), "jeedom-reset", func(context.Context, *tasks.Progress) error { t.Fatal("reset ran during download"); return nil }); !errors.Is(err, lock.ErrBusy) {
		t.Fatal(err)
	}
	data, err := io.ReadAll(a)
	if err != nil || string(data) != "archive-data" {
		t.Fatal(string(data), err)
	}
	if err = a.Close(); err != nil {
		t.Fatal(err)
	}
	l, err := lock.Acquire(m.Tasks.LockPath)
	if err != nil {
		t.Fatal(err)
	}
	l.Close()
	putLocal(t, root, "backup/backup récent.tar.gz", "replacement")
	if _, err = m.OpenBackup(context.Background(), items[0].Name, items[0].Revision); !errors.Is(err, ErrBackupChanged) {
		t.Fatal(err)
	}
	os.Remove(filepath.Join(root, "backup/older.tar.gz"))
	if _, err = m.OpenBackup(context.Background(), items[1].Name, items[1].Revision); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	// All error paths release their shared lock too.
	l, err = lock.Acquire(m.Tasks.LockPath)
	if err != nil {
		t.Fatal(err)
	}
	l.Close()
}
func TestLocalReadersRejectForeignStorageAndPendingReset(t *testing.T) {
	for _, scenario := range []string{"foreign-volume", "remote-volume", "volume-options", "foreign-container", "mount-mismatch", "reset", "busy", "no-daemon"} {
		t.Run(scenario, func(t *testing.T) {
			m, f, _ := localFixture(t)
			v := f.volumes[HTMLVolume]
			switch scenario {
			case "foreign-volume":
				v.Labels = nil
			case "remote-volume":
				v.Driver = "nfs"
			case "volume-options":
				v.Options = map[string]string{"device": "/"}
			case "foreign-container":
				f.container.Config.Labels = nil
			case "mount-mismatch":
				f.container.Mounts[0].Source = "/foreign"
			case "reset":
				s := stateOf(t, m)
				s.Mode = "maintenance"
				s.Reset = &ResetPlan{Confirmed: true, Phase: "prepared", InstanceID: strings.Repeat("f", 32), Mode: "auto"}
				if err := SaveState(m.StatePath, s); err != nil {
					t.Fatal(err)
				}
			case "busy":
				l, err := lock.Acquire(m.Tasks.LockPath)
				if err != nil {
					t.Fatal(err)
				}
				defer l.Close()
			case "no-daemon":
				f.negotiateErr = errors.New("Docker offline")
			}
			f.volumes[HTMLVolume] = v
			if _, err := m.Backups(context.Background()); err == nil {
				t.Fatal("unsafe listing accepted")
			}
			if _, err := m.InstalledCore(context.Background()); err == nil {
				t.Fatal("unsafe core read accepted")
			}
		})
	}
}
func TestLocalFilesRejectTraversalLinksAndSpecialFiles(t *testing.T) {
	m, _, root := localFixture(t)
	for _, name := range []string{"../x.tar.gz", "/tmp/x.tar.gz", `..\x.tar.gz`, ".hidden.tar.gz", "a\n.tar.gz", "x.php"} {
		if _, err := m.OpenBackup(context.Background(), name, strings.Repeat("a", 64)); !errors.Is(err, ErrBackupName) {
			t.Fatal(name, err)
		}
	}
	outside := t.TempDir()
	putLocal(t, outside, "secret.tar.gz", "secret")
	os.Symlink(filepath.Join(outside, "secret.tar.gz"), filepath.Join(root, "backup/link.tar.gz"))
	if _, err := m.OpenBackup(context.Background(), "link.tar.gz", strings.Repeat("a", 64)); err == nil {
		t.Fatal("symlink served")
	}
	os.Link(filepath.Join(outside, "secret.tar.gz"), filepath.Join(root, "backup/hard.tar.gz"))
	if _, err := m.Backups(context.Background()); err == nil {
		t.Fatal("hardlink listed")
	}
	if _, err := m.OpenBackup(context.Background(), "hard.tar.gz", strings.Repeat("a", 64)); err == nil {
		t.Fatal("hardlink served")
	}
	os.Remove(filepath.Join(root, "backup/hard.tar.gz"))
	syscall.Mkfifo(filepath.Join(root, "backup/fifo.tar.gz"), 0600)
	if _, err := m.OpenBackup(context.Background(), "fifo.tar.gz", strings.Repeat("a", 64)); err == nil {
		t.Fatal("FIFO served")
	}
	os.RemoveAll(filepath.Join(root, "backup"))
	os.Symlink(outside, filepath.Join(root, "backup"))
	if _, err := m.Backups(context.Background()); err == nil {
		t.Fatal("outside backup directory listed")
	}
	os.Remove(filepath.Join(root, "backup"))
	if err := syscall.Mkfifo(filepath.Join(root, "backup"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Backups(context.Background()); err == nil {
		t.Fatal("FIFO backup directory accepted")
	}
	os.Remove(filepath.Join(root, "core/config/version"))
	os.Symlink(filepath.Join(outside, "secret.tar.gz"), filepath.Join(root, "core/config/version"))
	if _, err := m.InstalledCore(context.Background()); err == nil {
		t.Fatal("outside version file read")
	}
}

package deploy

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type transitionEngine struct {
	*fakeEngine
	t                         *testing.T
	root                      string
	backupCalls, restoreCalls int
	backupErr, restoreErr     error
	corrupt                   bool
	restoreHealthy            bool
	loseDelete                string
}

func writeTransitionArchive(t *testing.T, path string) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	for name, data := range map[string]string{"DB_backup.sql": "CREATE TABLE test (id int);", "core/config/version": "4.6.2"} {
		if err = tw.WriteHeader(&tar.Header{Name: "./" + name, Mode: 0644, Size: int64(len(data))}); err != nil {
			t.Fatal(err)
		}
		if _, err = tw.Write([]byte(data)); err != nil {
			t.Fatal(err)
		}
	}
	if err = tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err = gz.Close(); err != nil {
		t.Fatal(err)
	}
}

func (e *transitionEngine) ExecMaintenance(ctx context.Context, id string, argv []string) ([]byte, error) {
	if e.container == nil || e.container.ID != id || !e.container.State.Running {
		e.t.Fatal("maintenance ran on an unrecognized/stopped container")
	}
	if len(argv) != 10 || strings.Join(argv[:8], "|") != "flock|--nonblock|/tmp/jeehost-image-maintenance.lock|timeout|--signal=TERM|--kill-after=30s|1800s|php" || argv[8] != "-r" {
		e.t.Fatal("unbounded maintenance command", argv[:len(argv)-1])
	}
	script := argv[len(argv)-1]
	if strings.Contains(script, "install/backup.php") {
		e.backupCalls++
		if e.stops != 0 || len(e.volumeRemoves) != 0 {
			e.t.Fatal("backup happened after interruption/deletion")
		}
		if e.backupErr != nil {
			return nil, e.backupErr
		}
		os.MkdirAll(filepath.Join(e.root, "backup"), 0755)
		path := filepath.Join(e.root, "backup/new.tar.gz")
		writeTransitionArchive(e.t, path)
		if e.corrupt {
			os.WriteFile(path, []byte("truncated"), 0600)
		}
		return json.Marshal(map[string]string{"path": "/var/www/html/backup/new.tar.gz"})
	}
	e.restoreCalls++
	if e.restoreHealthy {
		e.container.State.Health.Status = "healthy"
	}
	if len(e.volumeRemoves) != 2 {
		e.t.Fatal("restore without resetting both volumes")
	}
	entries, err := filepath.Glob(filepath.Join(e.root, "backup/backup-jeehost-image-*.tar.gz"))
	if err != nil || len(entries) != 1 {
		e.t.Fatal("protected backup not copied to fresh Jeedom")
	}
	if !strings.Contains(script, "$BACKUP_FILE") || !strings.Contains(script, "[END RESTORE SUCCESS]") || !strings.Contains(script, "$marker") {
		e.t.Fatal("restore has no explicit file/result guard")
	}
	return []byte("JEEHOST_RESTORE_OK"), e.restoreErr
}

func (e *transitionEngine) RemoveVolume(ctx context.Context, name string) error {
	if err := e.fakeEngine.RemoveVolume(ctx, name); err != nil {
		return err
	}
	if e.loseDelete == name {
		e.loseDelete = ""
		return errors.New("lost DELETE response")
	}
	return nil
}

func TestImageRestoreResumesAfterLostVolumeDeletionResponse(t *testing.T) {
	for _, volume := range []string{HTMLVolume, SQLVolume} {
		t.Run(volume, func(t *testing.T) {
			m, e := transitionFixture(t)
			e.loseDelete = volume
			if err := transitionTask(m, ImageTransitionRequest{Confirm: true, Strategy: ImageRestore, InstanceID: stateOf(t, m).ID}); err == nil {
				t.Fatal("lost response was not reported")
			}
			if err := imageTask(m, false); err != nil {
				t.Fatal(err)
			}
			if len(e.volumeRemoves) != 2 || e.backupCalls != 1 || e.restoreCalls != 1 {
				t.Fatal("resume repeated destruction or backup", e.volumeRemoves)
			}
		})
	}
}

func TestImageRestoreCanReinitializeTheSameImage(t *testing.T) {
	m, e := transitionFixture(t)
	e.nextDigest, e.nextImageID = "", ""
	before := stateOf(t, m)
	if err := transitionTask(m, ImageTransitionRequest{Confirm: true, Strategy: ImageRestore, InstanceID: before.ID}); err != nil {
		t.Fatal(err)
	}
	after := stateOf(t, m)
	if after.ID == before.ID || len(e.volumeRemoves) != 2 || e.restoreCalls != 1 || after.ImageID != before.ImageID {
		t.Fatal("same-image restoration skipped", after)
	}
}

func transitionFixture(t *testing.T) (*Manager, *transitionEngine) {
	t.Helper()
	m, f, root := localFixture(t)
	e := &transitionEngine{fakeEngine: f, t: t, root: root}
	m.Engine = func() (Engine, error) { return e, nil }
	f.afterVolumeRemove = func(name string) {
		if name == HTMLVolume {
			os.RemoveAll(root)
		}
	}
	f.afterVolumeCreate = func(name string) {
		if name == HTMLVolume {
			os.MkdirAll(root, 0755)
			v := f.volumes[name]
			v.Mountpoint = root
			f.volumes[name] = v
		}
	}
	newRemote(f)
	return m, e
}

func transitionTask(m *Manager, r ImageTransitionRequest) error {
	_, err := m.Tasks.Run(context.Background(), "image-update", m.ImageTransitionWork(r))
	return err
}

func TestImageTransitionChoices(t *testing.T) {
	for _, strategy := range []string{ImageDirect, "", ImageBackup, ImageRestore} {
		t.Run("strategy="+strategy, func(t *testing.T) {
			m, e := transitionFixture(t)
			before := stateOf(t, m)
			putLocal(t, e.root, "sentinel", "old files")
			if err := transitionTask(m, ImageTransitionRequest{Confirm: true, Strategy: strategy, InstanceID: before.ID}); err != nil {
				t.Fatal(err)
			}
			after := stateOf(t, m)
			if after.ImageChange != nil || after.Mode != before.Mode || after.Desired != before.Desired || after.PinnedImage == before.PinnedImage || !e.container.State.Running {
				t.Fatal("transition failed", after)
			}
			if strategy == ImageDirect {
				if e.backupCalls != 0 || e.restoreCalls != 0 || len(e.volumeRemoves) != 0 {
					t.Fatal("direct did maintenance")
				}
			} else if e.backupCalls != 1 {
				t.Fatal("missing backup", e.backupCalls)
			}
			if strategy == ImageRestore {
				if e.restoreCalls != 1 || len(e.volumeRemoves) != 2 || after.ID == before.ID {
					t.Fatal("missing reset/restore", after)
				}
				if _, err := os.Stat(filepath.Join(e.root, "sentinel")); !errors.Is(err, os.ErrNotExist) {
					t.Fatal("old data retained")
				}
				if items, err := m.Backups(context.Background()); err != nil || len(items) != 1 {
					t.Fatal("restored backup is not downloadable", items, err)
				}
			} else {
				if e.restoreCalls != 0 || len(e.volumeRemoves) != 0 || after.ID != before.ID {
					t.Fatal("data unexpectedly reset")
				}
				if _, err := os.Stat(filepath.Join(e.root, "sentinel")); err != nil {
					t.Fatal("old data removed", err)
				}
			}
		})
	}
}

func TestImageBackupFailureNeverStopsOrDeletes(t *testing.T) {
	for _, failure := range []string{"command", "corrupt", "stopped", "stale"} {
		t.Run(failure, func(t *testing.T) {
			m, e := transitionFixture(t)
			r := ImageTransitionRequest{Confirm: true, Strategy: ImageRestore, InstanceID: stateOf(t, m).ID}
			switch failure {
			case "command":
				e.backupErr = errors.New("secret output must not leak")
			case "corrupt":
				e.corrupt = true
			case "stopped":
				e.container.State.Running = false
			case "stale":
				r.InstanceID = strings.Repeat("f", 32)
			}
			if err := transitionTask(m, r); err == nil || strings.Contains(err.Error(), "secret output") {
				t.Fatal(err)
			}
			if e.stops != 0 || e.removes != 0 || len(e.volumeRemoves) != 0 {
				t.Fatal("failed backup interrupted Jeedom")
			}
		})
	}
}

func TestImageRestoreFailureResumesWithoutBackupOrReset(t *testing.T) {
	m, e := transitionFixture(t)
	e.restoreErr = errors.New("lost connection")
	r := ImageTransitionRequest{Confirm: true, Strategy: ImageRestore, InstanceID: stateOf(t, m).ID}
	if err := transitionTask(m, r); err == nil {
		t.Fatal("restore error hidden")
	}
	pending := stateOf(t, m)
	if pending.Mode != "maintenance" || pending.ImageChange.Phase != "restoring" {
		t.Fatal("missing durable restore plan", pending)
	}
	if _, err := os.Stat(m.imageBackupPath(pending.ImageChange)); err != nil {
		t.Fatal("protected backup lost", err)
	}
	putLocal(t, e.root, "new-sentinel", "already recreated")
	e.restoreErr = nil
	e.container.State.Health.Status = "unhealthy"
	e.restoreHealthy = true
	// The ordinary resume entry point must honor the persisted restore mode.
	if err := imageTask(m, false); err != nil {
		t.Fatal(err)
	}
	if e.backupCalls != 1 || e.restoreCalls != 2 || len(e.volumeRemoves) != 2 {
		t.Fatal("resume repeated backup/reset", e.backupCalls, e.restoreCalls, e.volumeRemoves)
	}
	if _, err := os.Stat(filepath.Join(e.root, "new-sentinel")); err != nil {
		t.Fatal("resume erased new data")
	}
}

func TestImageTransitionRejectsTamperedProtectedBackupBeforeDeletion(t *testing.T) {
	m, e := transitionFixture(t)
	e.stopErr = errors.New("stop failed")
	if err := transitionTask(m, ImageTransitionRequest{Confirm: true, Strategy: ImageRestore, InstanceID: stateOf(t, m).ID}); err == nil {
		t.Fatal("stop error hidden")
	}
	pending := stateOf(t, m)
	if err := os.WriteFile(m.imageBackupPath(pending.ImageChange), []byte("corrupt"), 0600); err != nil {
		t.Fatal(err)
	}
	e.stopErr = nil
	if err := imageTask(m, false); err == nil {
		t.Fatal("tampered backup accepted")
	}
	if e.removes != 0 || len(e.volumeRemoves) != 0 {
		t.Fatal("tampered backup allowed deletion")
	}
}

// La validation complète produit la même empreinte que la simple relecture
// SHA-256 utilisée ensuite pour la copie protégée et les reprises.
func TestImageBackupHashMatchesFullValidation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "backup.tar.gz")
	writeTransitionArchive(t, path)
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	full, err := checkImageBackup(context.Background(), f, false)
	if err != nil {
		t.Fatal(err)
	}
	quick, err := hashImageBackup(context.Background(), f)
	if err != nil || quick != full {
		t.Fatal("hash differs from validated archive", quick, full, err)
	}
	if offset, _ := f.Seek(0, io.SeekCurrent); offset != 0 {
		t.Fatal("backup not rewound for the following copy")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err = hashImageBackup(ctx, f); !errors.Is(err, context.Canceled) {
		t.Fatal("cancelled hash accepted", err)
	}
}

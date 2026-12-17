package tasks

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jeedom/jeehost/internal/atomicfile"
	"github.com/jeedom/jeehost/internal/lock"
)

func historyRecord(t *testing.T, m *Manager, id int, status string, finished time.Time, logs ...string) string {
	t.Helper()
	if logs == nil {
		logs = []string{}
	}
	record := Task{SchemaVersion: 1, ID: fmt.Sprintf("%032x", id), Kind: "diagnostic", Status: status, StartedAt: finished.Add(-time.Minute), FinishedAt: &finished, Logs: logs}
	if status == "running" {
		record.FinishedAt = nil
	}
	path := filepath.Join(m.Dir, record.ID+".json")
	if err := atomicfile.WriteJSON(path, record); err != nil {
		t.Fatal(err)
	}
	return path
}

func historyExists(t *testing.T, path string, want bool) {
	t.Helper()
	_, err := os.Lstat(path)
	if want && err != nil || !want && !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("%s: exists=%v, err=%v", path, want, err)
	}
}

func TestRetentionAgeAndRunningTasks(t *testing.T) {
	m := manager(t)
	now := time.Now().UTC()
	var expired []string
	for i, status := range []string{"succeeded", "failed", "interrupted"} {
		expired = append(expired, historyRecord(t, m, i+1, status, now.Add(-HistoryMaxAge-time.Second)))
	}
	boundary := historyRecord(t, m, 4, "failed", now.Add(-HistoryMaxAge))
	running := historyRecord(t, m, 5, "running", now.Add(-2*HistoryMaxAge))
	future := historyRecord(t, m, 6, "succeeded", now.Add(time.Hour))
	// Retention starts at completion, even for a long operation.
	recent := historyRecord(t, m, 7, "succeeded", now)
	var long Task
	if err := atomicfile.ReadJSON(recent, &long); err != nil {
		t.Fatal(err)
	}
	long.StartedAt = now.Add(-2 * HistoryMaxAge)
	if err := atomicfile.WriteJSON(recent, long); err != nil {
		t.Fatal(err)
	}
	l, err := lock.Acquire(m.LockPath)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if err := m.prune(now); err != nil {
		t.Fatal(err)
	}
	for _, path := range expired {
		historyExists(t, path, false)
	}
	for _, path := range []string{boundary, running, future, recent} {
		historyExists(t, path, true)
	}
}

func TestRetentionCountKeepsNewestCompletedTasks(t *testing.T) {
	m := manager(t)
	now := time.Now().UTC()
	oldest := ""
	for i := range HistoryMaxCount + 1 {
		path := historyRecord(t, m, i+1, "succeeded", now.Add(time.Duration(i-HistoryMaxCount)*time.Second))
		if i == 0 {
			oldest = path
		}
	}
	running := historyRecord(t, m, HistoryMaxCount+2, "running", now)
	if err := m.Prune(); err != nil {
		t.Fatal(err)
	}
	historyExists(t, oldest, false)
	historyExists(t, running, true)
	items, err := m.List()
	if err != nil || len(items) != HistoryMaxCount+1 {
		t.Fatal("incorrect retained count", len(items), err)
	}
}

func TestRetentionBytesKeepsNewestCompletedTasks(t *testing.T) {
	m := manager(t)
	now := time.Now().UTC()
	paths := []string{}
	var total int64
	// Each record is readable (<1 MiB) and there are fewer than 500 records.
	for i := range 12 {
		path := historyRecord(t, m, i+1, "failed", now.Add(time.Duration(i-12)*time.Second), strings.Repeat("x", 900000))
		paths = append(paths, path)
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		total += info.Size()
	}
	if total <= HistoryMaxBytes {
		t.Fatal("fixture does not exceed byte limit")
	}
	running := historyRecord(t, m, 13, "running", now, strings.Repeat("x", 900000))
	if err := m.Prune(); err != nil {
		t.Fatal(err)
	}
	historyExists(t, paths[0], false)
	var retained int64
	for _, path := range paths[1:] {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal("newer record deleted before oldest", err)
		}
		retained += info.Size()
	}
	if retained > HistoryMaxBytes {
		t.Fatal("byte limit exceeded", retained)
	}
	historyExists(t, running, true)
}

func TestRetentionLockAndUnrelatedFiles(t *testing.T) {
	m := manager(t)
	old := historyRecord(t, m, 1, "succeeded", time.Now().Add(-2*HistoryMaxAge))
	l, err := lock.Acquire(m.LockPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Prune(); !errors.Is(err, lock.ErrBusy) {
		t.Fatal("cleanup ignored operation lock", err)
	}
	historyExists(t, old, true)
	l.Close()
	broken := filepath.Join(m.Dir, "broken.json")
	note := filepath.Join(m.Dir, "notes.txt")
	for _, path := range []string{broken, note} {
		if err := os.WriteFile(path, []byte("keep this evidence"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	// Even a symlink to a valid old record must be left alone.
	external := manager(t)
	target := historyRecord(t, external, 2, "succeeded", time.Now().Add(-2*HistoryMaxAge))
	link := filepath.Join(m.Dir, filepath.Base(target))
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	directory := filepath.Join(m.Dir, "directory.json")
	if err := os.Mkdir(directory, 0700); err != nil {
		t.Fatal(err)
	}
	if err := m.Prune(); err == nil {
		t.Fatal("corrupt history not reported")
	}
	historyExists(t, old, false)
	for _, path := range []string{broken, note, link, target, directory} {
		historyExists(t, path, true)
	}
}

func TestAutomaticRetention(t *testing.T) {
	for _, mode := range []string{"run", "start", "recover"} {
		t.Run(mode, func(t *testing.T) {
			m := manager(t)
			old := historyRecord(t, m, 1, "succeeded", time.Now().Add(-2*HistoryMaxAge))
			work := func(context.Context, *Progress) error { return nil }
			var err error
			switch mode {
			case "run":
				_, err = m.Run(context.Background(), "diagnostic", work)
			case "start":
				_, err = m.Start(context.Background(), "diagnostic", work)
				m.Wait()
			case "recover":
				historyRecord(t, m, 2, "running", time.Now().Add(-2*HistoryMaxAge))
				err = m.Recover()
			}
			if err != nil {
				t.Fatal(err)
			}
			historyExists(t, old, false)
			items, err := m.List()
			if err != nil || len(items) != 1 || items[0].FinishedAt == nil {
				t.Fatal("latest operation lost", items, err)
			}
		})
	}
}

func TestRetentionMissingDirectory(t *testing.T) {
	if err := manager(t).Prune(); err != nil {
		t.Fatal(err)
	}
}

func TestRetentionDuringStatusReads(t *testing.T) {
	m := manager(t)
	for i := range 100 {
		historyRecord(t, m, i+1, "succeeded", time.Now().Add(-2*HistoryMaxAge))
	}
	done := make(chan error, 1)
	go func() {
		for range 10 {
			if _, err := m.List(); err != nil {
				done <- err
				return
			}
		}
		done <- nil
	}()
	if err := m.Prune(); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal("cleanup reported as corrupt history to a reader", err)
	}
}

func TestRetentionErrorPreservesOperationResult(t *testing.T) {
	m := manager(t)
	task, err := m.Run(context.Background(), "diagnostic", func(context.Context, *Progress) error {
		return os.WriteFile(filepath.Join(m.Dir, "broken.json"), []byte("invalid"), 0600)
	})
	if err != nil || task.Status != "succeeded" {
		t.Fatal("cleanup failure changed a successful operation", task, err)
	}
	var saved Task
	if err := atomicfile.ReadJSON(filepath.Join(m.Dir, task.ID+".json"), &saved); err != nil || saved.Status != "succeeded" {
		t.Fatal("successful result not persisted", saved, err)
	}
}

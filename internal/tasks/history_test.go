package tasks

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jeedom/jeehost/internal/atomicfile"
)

func TestHistoryCacheTracksExternalWritesAndRemoval(t *testing.T) {
	m := manager(t)
	path := historyRecord(t, m, 1, "running", time.Now().UTC(), "initial")
	items, err := m.List()
	if err != nil || len(items) != 1 || len(m.history) != 1 {
		t.Fatal(items, err)
	}
	// Callers may alter their result, including pointer/slice fields.
	items[0].Logs[0] = "caller mutation"
	items, err = m.List()
	if err != nil || items[0].Logs[0] != "initial" {
		t.Fatal("cached record changed by its caller", items, err)
	}
	historyRecord(t, m, 1, "succeeded", time.Now().UTC(), "updated by CLI")
	items, err = m.List()
	if err != nil || items[0].Status != "succeeded" || items[0].Logs[0] != "updated by CLI" {
		t.Fatal("external atomic write not observed", items, err)
	}
	*items[0].FinishedAt = time.Time{}
	items, err = m.List()
	if err != nil || items[0].FinishedAt.IsZero() {
		t.Fatal("cached completion changed by its caller", items, err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	// An in-place edit with identical size and restored mtime still changes ctime.
	data = []byte(strings.ReplaceAll(string(data), "updated by CLI", "changed by CLI"))
	if err = os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.Chtimes(path, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	items, err = m.List()
	if err != nil || items[0].Logs[0] != "changed by CLI" {
		t.Fatal("in-place write not observed", items, err)
	}
	if err = os.WriteFile(path, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = m.List(); err == nil || len(m.history) != 0 {
		t.Fatal("corrupt record hidden by cache", err)
	}
	historyRecord(t, m, 1, "failed", time.Now().UTC(), "repaired")
	if items, err = m.List(); err != nil || len(items) != 1 {
		t.Fatal("repair not observed", items, err)
	}
	if err = os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if items, err = m.List(); err != nil || len(items) != 0 || len(m.history) != 0 {
		t.Fatal("removed record retained", items, err)
	}
}

func TestHistoryCacheConcurrentReadersAndBounds(t *testing.T) {
	m := manager(t)
	for i := range HistoryMaxCount + 2 {
		historyRecord(t, m, i, "succeeded", time.Now().UTC(), "entry")
	}
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			items, err := m.List()
			if err != nil || len(items) != HistoryMaxCount+2 {
				t.Error(len(items), err)
			}
			for _, item := range items {
				item.Logs[0] = "independent result"
				*item.FinishedAt = time.Time{}
			}
		})
	}
	wg.Wait()
	if len(m.history) != HistoryMaxCount {
		t.Fatal("unbounded history cache", len(m.history))
	}
	// Large records also respect the byte limit, even before retention runs.
	m = manager(t)
	for i := range 12 {
		historyRecord(t, m, i, "succeeded", time.Now().UTC(), strings.Repeat("x", 900000))
	}
	if items, err := m.List(); err != nil || len(items) != 12 {
		t.Fatal(len(items), err)
	}
	var bytes int64
	for _, cached := range m.history {
		bytes += cached.info.Size()
	}
	if bytes > HistoryMaxBytes || len(m.history) >= 12 {
		t.Fatal("history byte limit exceeded", bytes)
	}
}

func BenchmarkListHistory(b *testing.B) {
	for _, count := range []int{1, 100, 500} {
		b.Run(fmt.Sprint(count), func(b *testing.B) {
			root := b.TempDir()
			m := New(root, root)
			finished := time.Now().UTC()
			for i := range count {
				task := Task{SchemaVersion: 1, ID: fmt.Sprintf("%032x", i), Kind: "diagnostic", Status: "succeeded", StartedAt: finished.Add(-time.Duration(i+1) * time.Minute), FinishedAt: &finished, Step: "Terminé", Logs: make([]string, 20)}
				for j := range task.Logs {
					task.Logs[j] = "2026-10-23T08:00:00Z Contrôle de l’installation et du moteur Docker local"
				}
				if err := atomicfile.WriteJSON(filepath.Join(m.Dir, task.ID+".json"), task); err != nil {
					b.Fatal(err)
				}
			}
			if _, err := m.List(); err != nil {
				b.Fatal(err)
			}
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				items, err := m.List()
				if err != nil || len(items) != count {
					b.Fatal(len(items), err)
				}
			}
		})
	}
}

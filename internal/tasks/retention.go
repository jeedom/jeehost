package tasks

import (
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/jeedom/jeehost/internal/lock"
)

const (
	HistoryMaxAge   = 30 * 24 * time.Hour
	HistoryMaxCount = 500
	HistoryMaxBytes = 10 << 20
)

func (m *Manager) pruneHistory(now time.Time) {
	// A cleanup failure must not change an operation's result or disable Jeehost.
	if err := m.prune(now); err != nil {
		slog.Warn("Purge de l’historique incomplète", "error", err)
	}
}

// Prune removes the oldest completed tasks under the shared operation lock.
// Running tasks and invalid records are never deleted. Callers may retry later
// when another process holds the lock.
func (m *Manager) Prune() error {
	l, err := lock.Acquire(m.LockPath)
	if err != nil {
		return err
	}
	defer l.Close()
	return m.prune(time.Now().UTC())
}

// prune requires the operation lock, including when called at task completion.
func (m *Manager) prune(now time.Time) error {
	items, listErr := m.List()
	type record struct {
		id       string
		finished time.Time
		size     int64
	}
	var records []record
	var total int64
	problems := []error{listErr}
	for _, t := range items {
		if t.Status == "running" {
			continue
		}
		info, err := os.Lstat(filepath.Join(m.Dir, t.ID+".json"))
		if err != nil {
			problems = append(problems, err)
			continue
		}
		if !info.Mode().IsRegular() {
			continue
		}
		records = append(records, record{t.ID, *t.FinishedAt, info.Size()})
		total += info.Size()
	}
	sort.Slice(records, func(i, j int) bool {
		if records[i].finished.Equal(records[j].finished) {
			return records[i].id < records[j].id
		}
		return records[i].finished.Before(records[j].finished)
	})
	count := len(records)
	cutoff := now.Add(-HistoryMaxAge)
	for _, r := range records {
		if !r.finished.Before(cutoff) && count <= HistoryMaxCount && total <= HistoryMaxBytes {
			break
		}
		if err := os.Remove(filepath.Join(m.Dir, r.id+".json")); err != nil {
			problems = append(problems, err)
			continue
		}
		count--
		total -= r.size
	}
	return errors.Join(problems...)
}

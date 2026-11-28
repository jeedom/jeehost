package tasks

import (
	"os"
	"slices"
	"syscall"
)

// List still discovers and stats every record, including changes made by other
// processes. Only decoding is cached, within the same limits as retained history.
// No errors or symlinks are cached; removed records disappear on the next List.
type historyEntry struct {
	info os.FileInfo
	task Task
}

func sameHistoryFile(current, previous os.FileInfo) bool {
	a, aOK := current.Sys().(*syscall.Stat_t)
	b, bOK := previous.Sys().(*syscall.Stat_t)
	return current.Mode().IsRegular() && aOK && bOK && os.SameFile(current, previous) &&
		current.Size() == previous.Size() && current.ModTime().Equal(previous.ModTime()) && a.Ctim == b.Ctim
}

func cloneTask(t Task) Task {
	t.Logs = slices.Clone(t.Logs)
	if t.ImagePullPercent != nil {
		percent := *t.ImagePullPercent
		t.ImagePullPercent = &percent
	}
	if t.FinishedAt != nil {
		finished := *t.FinishedAt
		t.FinishedAt = &finished
	}
	return t
}

package service

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestJournalRetentionRetriesInterruptedApply(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "etc", "40-jeego-retention.conf")
	stateDir := filepath.Join(root, "state")
	var calls []string
	rotationErr := errors.New("rotation en échec")
	run := func(_ context.Context, name string, args ...string) error {
		contents, err := os.ReadFile(path)
		if err != nil || string(contents) != journalRetention {
			t.Fatalf("policy must exist before running %s: %s (%v)", name, contents, err)
		}
		calls = append(calls, name+" "+strings.Join(args, " "))
		if name == "journalctl" && len(calls) == 2 {
			return rotationErr
		}
		return nil
	}
	if err := ensureJournalRetention(t.Context(), path, stateDir, run); !errors.Is(err, rotationErr) {
		t.Fatalf("expected first apply to fail: %v", err)
	}
	for range 2 {
		if err := ensureJournalRetention(t.Context(), path, stateDir, run); err != nil {
			t.Fatal(err)
		}
	}
	want := []string{"systemctl restart systemd-journald.service", "journalctl --rotate", "systemctl restart systemd-journald.service", "journalctl --rotate"}
	if !slices.Equal(calls, want) {
		t.Fatalf("commands: got %v, want %v", calls, want)
	}
}

func TestJournalRetentionRespectsLocalMask(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "40-jeego-retention.conf")
	if err := os.Symlink("/dev/null", path); err != nil {
		t.Fatal(err)
	}
	if err := ensureJournalRetention(t.Context(), path, root, func(context.Context, string, ...string) error {
		t.Fatal("masked policy must not run a command")
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if target, err := os.Readlink(path); err != nil || target != "/dev/null" {
		t.Fatalf("mask changed: %q, %v", target, err)
	}
}

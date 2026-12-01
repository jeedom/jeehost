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

func TestJournalPolicyUpgradesPreviousPolicyAndRetriesInterruptedApply(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "etc")
	stateDir := filepath.Join(root, "state")
	previous := strings.Replace(journalRetention, "Storage=persistent\n", "", 1)
	for _, target := range []struct{ dir, name string }{{dir, "40-jeego-retention.conf"}, {stateDir, "journal-retention.applied"}} {
		if err := os.MkdirAll(target.dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(target.dir, target.name), []byte(previous), 0600); err != nil {
			t.Fatal(err)
		}
	}
	var calls []string
	rotationErr := errors.New("rotation en échec")
	run := func(_ context.Context, name string, args ...string) error {
		for path, policy := range map[string]string{"40-jeego-retention.conf": journalRetention, "zz-jeego-syslog.conf": journalSyslog} {
			contents, err := os.ReadFile(filepath.Join(dir, path))
			if err != nil || string(contents) != policy {
				t.Fatalf("%s must exist before running %s: %s (%v)", path, name, contents, err)
			}
		}
		calls = append(calls, name+" "+strings.Join(args, " "))
		if name == "journalctl" && args[0] == "--rotate" && len(calls) == 3 {
			return rotationErr
		}
		return nil
	}
	if err := ensureJournalPolicy(t.Context(), dir, stateDir, run); !errors.Is(err, rotationErr) {
		t.Fatalf("expected first apply to fail: %v", err)
	}
	for range 2 {
		if err := ensureJournalPolicy(t.Context(), dir, stateDir, run); err != nil {
			t.Fatal(err)
		}
	}
	apply := []string{"systemctl restart systemd-journald.service", "journalctl --flush", "journalctl --rotate"}
	want := slices.Concat(apply, apply)
	if !slices.Equal(calls, want) {
		t.Fatalf("commands: got %v, want %v", calls, want)
	}
}

func TestJournalPolicyRespectsLocalMask(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "40-jeego-retention.conf")
	if err := os.Symlink("/dev/null", path); err != nil {
		t.Fatal(err)
	}
	if err := ensureJournalPolicy(t.Context(), root, root, func(context.Context, string, ...string) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if target, err := os.Readlink(path); err != nil || target != "/dev/null" {
		t.Fatalf("mask changed: %q, %v", target, err)
	}
	if contents, err := os.ReadFile(filepath.Join(root, "zz-jeego-syslog.conf")); err != nil || string(contents) != journalSyslog {
		t.Fatalf("syslog policy missing: %s, %v", contents, err)
	}
}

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
	journalRetention := (JournalRetention{Hours: 168, MaxMiB: 128}).dropIn()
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
	policy := &JournalPolicy{dir: dir, stateDir: stateDir, run: run}
	if err := policy.Ensure(t.Context()); !errors.Is(err, rotationErr) {
		t.Fatalf("expected first apply to fail: %v", err)
	}
	for range 2 {
		if err := policy.Ensure(t.Context()); err != nil {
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
	policy := &JournalPolicy{dir: root, stateDir: root, run: func(context.Context, string, ...string) error { return nil }}
	if err := policy.Ensure(t.Context()); err != nil {
		t.Fatal(err)
	}
	if target, err := os.Readlink(path); err != nil || target != "/dev/null" {
		t.Fatalf("mask changed: %q, %v", target, err)
	}
	if contents, err := os.ReadFile(filepath.Join(root, "zz-jeego-syslog.conf")); err != nil || string(contents) != journalSyslog {
		t.Fatalf("syslog policy missing: %s, %v", contents, err)
	}
}

func TestCustomJournalRetentionPersistsAndCanRetry(t *testing.T) {
	root := t.TempDir()
	settings := JournalRetention{Hours: 6, MaxMiB: 137}
	var calls int
	p := JournalPolicy{dir: filepath.Join(root, "etc"), stateDir: filepath.Join(root, "state"), run: func(context.Context, string, ...string) error {
		calls++
		if calls == 1 {
			return errors.New("reload failed")
		}
		return nil
	}}
	if err := p.Save(t.Context(), settings); err == nil {
		t.Fatal("failed apply reported success")
	}
	if pending, err := p.Pending(settings); err != nil || !pending {
		t.Fatal(pending, err)
	}
	if saved, err := p.Settings(); err != nil || saved != settings {
		t.Fatal(saved, err)
	}
	if err := p.Ensure(t.Context()); err != nil {
		t.Fatal(err)
	}
	if pending, err := p.Pending(settings); err != nil || pending {
		t.Fatal(pending, err)
	}
	data, err := os.ReadFile(filepath.Join(p.dir, "40-jeego-retention.conf"))
	if err != nil || !strings.Contains(string(data), "MaxRetentionSec=6h\nMaxFileSec=6h\nSystemMaxUse=137M\n") {
		t.Fatal(string(data), err)
	}
	if strings.Contains(string(data), "ForwardToSyslog") {
		t.Fatal("syslog setting mixed with retention")
	}
	if err := p.Save(t.Context(), settings); err != nil || calls != 4 {
		t.Fatal(calls, err)
	}
	for _, bad := range []JournalRetention{{0, 128}, {169, 128}, {24, 7}, {24, 4097}} {
		if err := p.Save(t.Context(), bad); err == nil {
			t.Fatal("accepted", bad)
		}
	}
	if saved, err := p.Settings(); err != nil || saved != settings {
		t.Fatal(saved, err)
	}
}

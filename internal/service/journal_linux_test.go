package service

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jeedom/jeehost/internal/atomicfile"
	"github.com/jeedom/jeehost/internal/logs"
)

func TestJournalPolicyUpgradesPreviousPolicyAndRetriesInterruptedApply(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "etc")
	stateDir := filepath.Join(root, "state")
	journalRetention := (JournalRetention{Hours: 168, MaxMiB: 128}).dropIn()
	previous := strings.Replace(journalRetention, "Storage=persistent\n", "", 1)
	for _, target := range []struct{ dir, name string }{{dir, "40-jeehost-retention.conf"}, {stateDir, "journal-retention.applied"}} {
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
		for path, policy := range map[string]string{"40-jeehost-retention.conf": journalRetention, "zz-jeehost-syslog.conf": journalSyslog} {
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
	if _, err := policy.reconcile(t.Context(), false); !errors.Is(err, rotationErr) {
		t.Fatalf("expected first apply to fail: %v", err)
	}
	for range 2 {
		if _, err := policy.reconcile(t.Context(), false); err != nil {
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
	path := filepath.Join(root, "40-jeehost-retention.conf")
	if err := os.Symlink("/dev/null", path); err != nil {
		t.Fatal(err)
	}
	policy := &JournalPolicy{dir: root, stateDir: root, run: func(context.Context, string, ...string) error { return nil }}
	if _, err := policy.reconcile(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	if target, err := os.Readlink(path); err != nil || target != "/dev/null" {
		t.Fatalf("mask changed: %q, %v", target, err)
	}
	if contents, err := os.ReadFile(filepath.Join(root, "zz-jeehost-syslog.conf")); err != nil || string(contents) != journalSyslog {
		t.Fatalf("syslog policy missing: %s, %v", contents, err)
	}
}

func TestCustomJournalRetentionPersistsAndCanRetry(t *testing.T) {
	root := t.TempDir()
	settings := JournalRetention{Hours: 6, MaxMiB: 137, Level: "notice"}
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
	if status, err := p.Status(true); err != nil || !status.Pending {
		t.Fatal(status, err)
	}
	if saved, err := p.Status(true); err != nil || saved.JournalRetention != settings {
		t.Fatal(saved, err)
	}
	if _, err := p.reconcile(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	if status, err := p.Status(true); err != nil || status.Pending {
		t.Fatal(status, err)
	}
	data, err := os.ReadFile(filepath.Join(p.dir, "40-jeehost-retention.conf"))
	if err != nil || !strings.Contains(string(data), "MaxRetentionSec=6h\nMaxFileSec=6h\nSystemMaxUse=137M\n") {
		t.Fatal(string(data), err)
	}
	if strings.Contains(string(data), "ForwardToSyslog") {
		t.Fatal("syslog setting mixed with retention")
	}
	if err := p.Save(t.Context(), settings); err != nil || calls != 4 {
		t.Fatal(calls, err)
	}
	for _, bad := range []JournalRetention{{Hours: 0, MaxMiB: 128}, {Hours: 169, MaxMiB: 128}, {Hours: 24, MaxMiB: 7}, {Hours: 24, MaxMiB: 4097}, {Hours: 24, MaxMiB: 128, Level: "trace"}} {
		if err := p.Save(t.Context(), bad); err == nil {
			t.Fatal("accepted", bad)
		}
	}
	if saved, err := p.Status(true); err != nil || saved.JournalRetention != settings {
		t.Fatal(saved, err)
	}
}

func TestDaemonEmissionUsesConservationOnUpgradeAndRestart(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "log-levels.json"), []byte(`{"jeehost":"error"}`), 0600); err != nil {
		t.Fatal(err)
	}
	p, err := OpenJournalPolicy(root)
	if err != nil || p.Level() != logs.LevelNotice {
		t.Fatalf("upgrade threshold: %v, %v", p.Level(), err)
	}
	p.dir, p.runtimeDir = filepath.Join(root, "etc"), filepath.Join(root, "run")
	p.run = func(context.Context, string, ...string) error { return nil }
	for _, setting := range []struct {
		stored string
		want   slog.Level
	}{
		{"info", slog.LevelInfo}, {"debug", slog.LevelDebug}, {"err", slog.LevelError},
		{"notice", logs.LevelNotice}, {"warning", slog.LevelWarn},
	} {
		if err := p.Save(t.Context(), JournalRetention{Hours: 24, MaxMiB: 128, Level: setting.stored}); err != nil {
			t.Fatal(err)
		}
		restarted, err := OpenJournalPolicy(root)
		if err != nil || p.Level() != setting.want || restarted.Level() != setting.want {
			t.Fatalf("setting %s: live %v, restarted %v, err %v", setting.stored, p.Level(), restarted.Level(), err)
		}
	}
}

func TestJournalVerboseSurvivesRestartAndRestoresLatestLevel(t *testing.T) {
	root := t.TempDir()
	p := &JournalPolicy{dir: filepath.Join(root, "etc"), runtimeDir: filepath.Join(root, "run"), stateDir: root, run: func(context.Context, string, ...string) error { return nil }}
	stateFile := filepath.Join(root, "journal-retention.json")
	if err := os.WriteFile(stateFile, []byte(`{"hours":36,"max_mib":137}`), 0600); err != nil {
		t.Fatal(err)
	}
	status, _ := p.Status(true)
	if status.Level != "notice" || status.Hours != 36 {
		t.Fatal(status)
	}
	if err := p.SetVerbose(t.Context(), true); err != nil {
		t.Fatal(err)
	}
	status, _ = p.Status(true)
	until := status.VerboseUntil
	if until == nil || time.Until(*until) < 59*time.Minute || time.Until(*until) > time.Hour {
		t.Fatal(status)
	}
	if err := p.SetVerbose(t.Context(), true); err != nil {
		t.Fatal(err)
	}
	if err := p.Save(t.Context(), JournalRetention{Hours: 36, MaxMiB: 137, Level: "warning"}); err != nil {
		t.Fatal(err)
	}
	if err := p.Save(t.Context(), JournalRetention{Hours: 24, MaxMiB: 100}); err != nil {
		t.Fatal(err)
	}
	restarted, err := OpenJournalPolicy(root)
	if err != nil || p.Level() != slog.LevelDebug || restarted.Level() != slog.LevelDebug {
		t.Fatalf("verbose threshold: live %v, restarted %v, err %v", p.Level(), restarted.Level(), err)
	}
	status, _ = p.Status(true)
	if status.Level != "warning" || status.VerboseUntil == nil || !status.VerboseUntil.Equal(*until) {
		t.Fatal(status)
	}
	override := filepath.Join(p.runtimeDir, "41-jeehost-verbose.conf")
	if err := os.Remove(override); err != nil {
		t.Fatal(err)
	}
	if _, err := p.reconcile(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(override); string(data) != journalVerbose {
		t.Fatal("temporary override not resumed")
	}
	// Resume the same worker with a nearly elapsed deadline and wait for real expiry.
	state, err := p.readState()
	if err != nil {
		t.Fatal(err)
	}
	end := time.Now().UTC().Add(150 * time.Millisecond)
	state.VerboseUntil = &end
	if err := atomicfile.WriteJSON(stateFile, state); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); p.Run(ctx, false, func(err error) { t.Error(err) }) }()
	defer func() { cancel(); <-done }()
	for deadline := time.Now().Add(4 * time.Second); ; {
		status, err = p.Status(true)
		if err == nil && status.VerboseUntil == nil && !status.Pending {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("deadline did not restore policy", status, err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if got := p.Level(); got != slog.LevelWarn {
		t.Fatalf("expired verbose threshold: %v", got)
	}
	if _, err := os.Stat(override); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(filepath.Join(p.dir, "40-jeehost-retention.conf")); !strings.Contains(string(data), "MaxLevelStore=warning\n") {
		t.Fatal(string(data))
	}
}

func TestJournalVerboseEarlyStopRetriesAfterRestart(t *testing.T) {
	root := t.TempDir()
	failReload := false
	p := &JournalPolicy{dir: filepath.Join(root, "etc"), runtimeDir: filepath.Join(root, "run"), stateDir: root, run: func(context.Context, string, ...string) error {
		if failReload {
			return errors.New("reload failed")
		}
		return nil
	}}
	if err := p.SetVerbose(t.Context(), true); err != nil {
		t.Fatal(err)
	}
	failReload = true
	if err := p.SetVerbose(t.Context(), false); err == nil {
		t.Fatal("expected failure")
	}
	if got := p.Level(); got != logs.LevelNotice {
		t.Fatalf("early stop continued emitting debug during retry: %v", got)
	}
	failReload = false
	if _, err := p.reconcile(t.Context(), true); err != nil {
		t.Fatal(err)
	}
	status, err := p.Status(false)
	if err != nil || status.VerboseUntil != nil || status.Pending || status.Level != "notice" {
		t.Fatal(status, err)
	}
}

package host

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jeedom/jeehost/internal/logs"
)

func TestJournalSourcesHaveFixedBoundedArguments(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "run/systemd/system"), 0700)
	calls := 0
	c := &Controller{Root: root, LogRun: func(ctx context.Context, args ...string) (logs.Snapshot, error) {
		calls++
		deadline, ok := ctx.Deadline()
		if !ok || time.Until(deadline) > 5*time.Second {
			t.Fatal("missing request deadline")
		}
		for _, arg := range []string{"--no-pager", "--quiet", "--all", "--lines=300", "--output=short-iso-precise"} {
			if !slices.Contains(args, arg) {
				t.Fatal(args)
			}
		}
		return logs.Snapshot{Logs: strings.Join(args, " ")}, nil
	}}
	for source, filter := range map[string]string{"system": "", "jeehost": "--unit=jeehost.service", "docker": "--unit=docker.service", "kernel": "--dmesg", "network": "--unit=NetworkManager.service"} {
		s, err := c.Logs(context.Background(), source)
		if err != nil || !strings.Contains(s.Logs, filter) {
			t.Fatal(s, err)
		}
	}
	for _, source := range []string{"", "../etc/shadow", "docker;id", "--follow"} {
		if _, err := c.Logs(context.Background(), source); err == nil {
			t.Fatal("arbitrary source accepted")
		}
	}
	if calls != 5 {
		t.Fatal("invalid source executed command")
	}
	c.LogRun = func(context.Context, ...string) (logs.Snapshot, error) {
		return logs.Snapshot{}, errors.New("journal unavailable")
	}
	if _, err := c.Logs(context.Background(), "system"); err == nil {
		t.Fatal("journal failure hidden")
	}
}

func TestJournalCommandUsesBoundedWritersAndCancellation(t *testing.T) {
	bin := t.TempDir()
	// A fake journalctl emits far more than the view's memory budget.
	script := "#!/bin/sh\nhead -c 2000000 /dev/zero\nprintf 'LATEST\\n'\n"
	os.WriteFile(filepath.Join(bin, "journalctl"), []byte(script), 0700)
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	s, err := journalCommand(context.Background(), "--lines=300")
	if err != nil || len(s.Logs) > logs.MaxBytes || !s.Truncated || !strings.HasSuffix(s.Logs, "LATEST\n") {
		t.Fatal("unbounded command output", len(s.Logs), err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err = journalCommand(ctx); err == nil {
		t.Fatal("cancelled request ignored")
	}
}

func TestJournalExportReadsRecentEntriesFirstAndStopsAtByteCap(t *testing.T) {
	bin := t.TempDir()
	os.WriteFile(filepath.Join(bin, "journalctl"), []byte("#!/bin/sh\nprintf 'NEWEST\\n'\nhead -c 6000000 /dev/zero\n"), 0700)
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	s, err := journalExportCommand(context.Background(), "--reverse", "--lines=all")
	if err != nil || !s.Truncated || s.Logs != "NEWEST\n" {
		t.Fatal(len(s.Logs), s.Truncated, err)
	}
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "run/systemd/system"), 0700)
	c := &Controller{Root: root, LogExportRun: func(ctx context.Context, args ...string) (logs.Snapshot, error) {
		if !slices.Contains(args, "--reverse") || !slices.Contains(args, "--lines=all") || !slices.Contains(args, "--unit=jeehost.service") {
			t.Fatal(args)
		}
		if _, ok := ctx.Deadline(); !ok {
			t.Fatal("unbounded export")
		}
		return logs.Snapshot{}, nil
	}}
	if _, err = c.ExportLogs(context.Background(), "jeehost"); err != nil {
		t.Fatal(err)
	}
	if _, err = c.ExportLogs(context.Background(), "jeehost;id"); err == nil {
		t.Fatal("untrusted source accepted")
	}
}

func TestNetworkLogsAndExportSelectTheSameFixedUnits(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "run/systemd/system"), 0700)
	check := func(_ context.Context, args ...string) (logs.Snapshot, error) {
		for _, unit := range []string{"jeehost.service", "NetworkManager.service", "ModemManager.service", "systemd-resolved.service", "wpa_supplicant.service", "wpa_supplicant@*.service", "wpa_supplicant-nl80211@*.service"} {
			if !slices.Contains(args, "--unit="+unit) {
				t.Fatal(args)
			}
		}
		return logs.Snapshot{Logs: "4G et retour"}, nil
	}
	c := &Controller{Root: root, LogRun: check, LogExportRun: check}
	if _, err := c.Logs(context.Background(), "network"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.ExportLogs(context.Background(), "network"); err != nil {
		t.Fatal(err)
	}
}

func TestJournalPagesUseExclusiveReverseCursor(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "run/systemd/system"), 0700)
	entry := func(cursor, message string) string {
		return "{\"__CURSOR\":\"" + cursor + "\",\"__REALTIME_TIMESTAMP\":\"1763452800000000\",\"MESSAGE\":\"" + message + "\"}\n"
	}
	c := &Controller{Root: root, LogRun: func(_ context.Context, args ...string) (logs.Snapshot, error) {
		if !slices.Contains(args, "--reverse") || !slices.Contains(args, "--lines=301") || !slices.Contains(args, "--unit=jeehost.service") {
			t.Fatal(args)
		}
		if slices.Contains(args, "--after-cursor=latest") {
			return logs.Snapshot{Logs: entry("first", "message ancien")}, nil
		}
		return logs.Snapshot{Logs: strings.Repeat(entry("latest", "message récent"), 300) + entry("first", "message ancien")}, nil
	}}
	page, err := c.LogPage(context.Background(), "jeehost", "")
	if err != nil || page.PreviousCursor == "" || strings.Contains(page.Logs, "message ancien") {
		t.Fatal("invalid initial journal page", err)
	}
	previous, err := c.LogPage(context.Background(), "jeehost", page.PreviousCursor)
	if err != nil || !strings.HasSuffix(previous.Logs, "message ancien") || previous.PreviousCursor != "" {
		t.Fatal("invalid previous journal page", previous, err)
	}
	if _, err := c.LogPage(context.Background(), "system", page.PreviousCursor); err == nil {
		t.Fatal("cursor reused for a different source")
	}
}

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

	"github.com/jeedom/jeego/internal/logs"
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
	for source, filter := range map[string]string{"system": "", "jeego": "--unit=jeego.service", "docker": "--unit=docker.service", "kernel": "--dmesg"} {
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
	if calls != 4 {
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

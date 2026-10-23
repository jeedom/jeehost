package host

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/jeedom/jeego/internal/logs"
)

func (c *Controller) Logs(ctx context.Context, source string) (logs.Snapshot, error) {
	args := []string{"--no-pager", "--quiet", "--all", "--lines=" + strconv.Itoa(logs.Lines), "--output=short-iso-precise"}
	switch source {
	case "system":
	case "kernel":
		args = append(args, "--dmesg")
	case "jeego", "docker":
		args = append(args, "--unit="+source+".service")
	default:
		return logs.Snapshot{}, errors.New("source de journaux système inconnue")
	}
	if err := c.check(); err != nil {
		return logs.Snapshot{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	run := c.LogRun
	if run == nil {
		run = journalCommand
	}
	return run(ctx, args...)
}

func journalCommand(ctx context.Context, args ...string) (logs.Snapshot, error) {
	cmd := exec.CommandContext(ctx, "journalctl", args...)
	cmd.Env = append(os.Environ(), "LC_ALL=C", "SYSTEMD_COLORS=0", "SYSTEMD_URLIFY=0")
	cmd.WaitDelay = time.Second
	var out, stderr logs.Buffer
	cmd.Stdout, cmd.Stderr = &out, &stderr
	if err := cmd.Run(); err != nil {
		return logs.Snapshot{}, fmt.Errorf("lecture du journal système : %w : %.500s", err, strings.TrimSpace(stderr.Snapshot().Logs))
	}
	return out.Snapshot(), nil
}

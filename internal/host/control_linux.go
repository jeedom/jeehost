package host

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/jeedom/jeehost/internal/logs"
)

type Runner func(context.Context, string, ...string) ([]byte, error)

// Controller operates on the host through fixed command arguments, never a shell.
type Controller struct {
	Root         string
	Run          Runner
	LogRun       func(context.Context, ...string) (logs.Snapshot, error)
	LogExportRun func(context.Context, ...string) (logs.Snapshot, error)
}

func NewController() *Controller { return &Controller{Root: "/", Run: hostCommand} }
func hostCommand(ctx context.Context, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	return cmd.CombinedOutput()
}
func (c *Controller) command(ctx context.Context, name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	out, err := c.Run(ctx, name, args...)
	if err != nil {
		return nil, fmt.Errorf("%s : %s : %w", name, strings.TrimSpace(string(out)), err)
	}
	return out, nil
}
func (c *Controller) check() error {
	if _, err := os.Stat(filepath.Join(c.Root, "run/systemd/system")); err != nil {
		return errors.New("gestion de l’hôte réservée à un système avec systemd")
	}
	return nil
}

// Schedule a normal systemd shutdown. The short timer lets the HTTP response
// and task journal reach disk before Jeehost and Docker are stopped by systemd.
func (c *Controller) Power(ctx context.Context, action string) error {
	if action != "reboot" && action != "poweroff" {
		return errors.New("action hôte inconnue")
	}
	if err := c.check(); err != nil {
		return err
	}
	_, err := c.command(ctx, "systemd-run", "--unit=jeehost-host-power", "--on-active=5s", "--timer-property=AccuracySec=1s", "--collect", "--no-ask-password", "--", "systemctl", "--no-block", action)
	return err
}

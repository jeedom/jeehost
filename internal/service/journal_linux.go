package service

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/jeedom/jeego/internal/atomicfile"
	"github.com/jeedom/jeego/internal/config"
)

const journalRetentionPath = "/etc/systemd/journald.conf.d/40-jeego-retention.conf"

const journalRetention = `# Géré par Jeego. Utilisez un fichier séparé pour les réglages locaux.
[Journal]
MaxRetentionSec=7day
MaxFileSec=1day
SystemMaxUse=128M
SystemKeepFree=512M
RuntimeMaxUse=32M
`

// EnsureJournalRetention applies the default host policy on new and updated installations.
func EnsureJournalRetention(ctx context.Context) error {
	return ensureJournalRetention(ctx, journalRetentionPath, config.DefaultStateDir, RunCommand)
}

func ensureJournalRetention(ctx context.Context, path, stateDir string, command func(context.Context, string, ...string) error) error {
	info, err := os.Lstat(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	changed := info == nil
	if info != nil {
		// systemd supports masking a drop-in with a link to /dev/null.
		if info.Mode()&os.ModeSymlink != 0 {
			return nil
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("fichier de rétention journald non régulier : %s", path)
		}
		current, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		changed = string(current) != journalRetention
	}
	appliedPath := filepath.Join(stateDir, "journal-retention.applied")
	applied, err := os.ReadFile(appliedPath)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if !changed && string(applied) == journalRetention {
		return nil
	}
	if changed {
		// Invalidate the receipt before writing, so interrupted runs are retried.
		if err := os.Remove(appliedPath); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			return err
		}
		if err := atomicfile.Write(path, []byte(journalRetention), 0644); err != nil {
			return err
		}
	}
	if err := command(ctx, "systemctl", "restart", "systemd-journald.service"); err != nil {
		return err
	}
	// Rotation also triggers journald's vacuum using the effective local policy.
	if err := command(ctx, "journalctl", "--rotate"); err != nil {
		return err
	}
	return atomicfile.Write(appliedPath, []byte(journalRetention), 0600)
}

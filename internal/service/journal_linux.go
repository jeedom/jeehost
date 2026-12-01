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

const journalConfigDir = "/etc/systemd/journald.conf.d"

const journalRetention = `# Géré par Jeego. Utilisez un fichier séparé pour les réglages locaux.
[Journal]
Storage=persistent
MaxRetentionSec=7day
MaxFileSec=1day
SystemMaxUse=128M
SystemKeepFree=512M
RuntimeMaxUse=32M
`

const journalSyslog = `# Géré par Jeego. Le journal système est conservé dans journald.
[Journal]
ForwardToSyslog=no
`

// EnsureJournalPolicy applies the default host settings on new and updated installations.
func EnsureJournalPolicy(ctx context.Context) error {
	return ensureJournalPolicy(ctx, journalConfigDir, config.DefaultStateDir, RunCommand)
}

func ensureJournalPolicy(ctx context.Context, dir, stateDir string, command func(context.Context, string, ...string) error) error {
	appliedPath := filepath.Join(stateDir, "journal-retention.applied")
	applied, err := os.ReadFile(appliedPath)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	policy := journalRetention + journalSyslog
	pending := string(applied) != policy
	for _, dropIn := range []struct{ name, contents string }{
		{"40-jeego-retention.conf", journalRetention},
		// Debian's vendor syslog.conf sorts after numeric drop-ins.
		{"zz-jeego-syslog.conf", journalSyslog},
	} {
		path := filepath.Join(dir, dropIn.name)
		write, err := journalDropInNeedsWrite(path, dropIn.contents)
		if err != nil {
			return err
		}
		if !write {
			continue
		}
		// Invalidate the receipt before writing, so interrupted runs are retried.
		if err := os.Remove(appliedPath); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if err := os.MkdirAll(dir, 0755); err != nil {
			return err
		}
		if err := atomicfile.Write(path, []byte(dropIn.contents), 0644); err != nil {
			return err
		}
		pending = true
	}
	if !pending {
		return nil
	}
	if err := command(ctx, "systemctl", "restart", "systemd-journald.service"); err != nil {
		return err
	}
	if err := command(ctx, "journalctl", "--flush"); err != nil {
		return err
	}
	// Rotation also triggers journald's vacuum using the effective local policy.
	if err := command(ctx, "journalctl", "--rotate"); err != nil {
		return err
	}
	return atomicfile.Write(appliedPath, []byte(policy), 0600)
}

func journalDropInNeedsWrite(path, contents string) (bool, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	// systemd supports masking a drop-in with a link to /dev/null.
	if info.Mode()&os.ModeSymlink != 0 {
		return false, nil
	}
	if !info.Mode().IsRegular() {
		return false, fmt.Errorf("fichier de configuration journald non régulier : %s", path)
	}
	current, err := os.ReadFile(path)
	return string(current) != contents, err
}

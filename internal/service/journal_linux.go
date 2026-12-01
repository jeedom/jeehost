package service

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"github.com/jeedom/jeego/internal/atomicfile"
	"github.com/jeedom/jeego/internal/config"
	"github.com/jeedom/jeego/internal/lock"
)

const journalConfigDir = "/etc/systemd/journald.conf.d"

const retentionTemplate = `# Géré par Jeego. Utilisez un fichier séparé pour les réglages locaux.
[Journal]
Storage=persistent
MaxRetentionSec=%s
MaxFileSec=%s
SystemMaxUse=%dM
SystemKeepFree=512M
RuntimeMaxUse=32M
`

const journalSyslog = `# Géré par Jeego. Le journal système est conservé dans journald.
[Journal]
ForwardToSyslog=no
`

type JournalRetention struct {
	Hours  int `json:"hours"`
	MaxMiB int `json:"max_mib"`
}

func (s JournalRetention) Validate() error {
	if s.Hours < 1 || s.Hours > 168 {
		return errors.New("la durée doit être comprise entre 1 et 168 heures")
	}
	if s.MaxMiB < 8 || s.MaxMiB > 4096 {
		return errors.New("la taille doit être comprise entre 8 et 4096 Mio")
	}
	return nil
}

func (s JournalRetention) dropIn() string {
	duration := func(hours int) string {
		if hours%24 == 0 {
			return fmt.Sprintf("%dday", hours/24)
		}
		return fmt.Sprintf("%dh", hours)
	}
	return fmt.Sprintf(retentionTemplate, duration(s.Hours), duration(min(s.Hours, 24)), s.MaxMiB)
}

type JournalPolicy struct {
	dir, stateDir string
	run           func(context.Context, string, ...string) error
	mu            sync.Mutex
}

func NewJournalPolicy() *JournalPolicy {
	return &JournalPolicy{dir: journalConfigDir, stateDir: config.DefaultStateDir, run: RunCommand}
}

func (p *JournalPolicy) Settings() (JournalRetention, error) {
	var saved JournalRetention
	err := atomicfile.ReadJSON(filepath.Join(p.stateDir, "journal-retention.json"), &saved)
	if errors.Is(err, os.ErrNotExist) {
		return JournalRetention{Hours: 168, MaxMiB: 128}, nil
	}
	if err != nil {
		return saved, err
	}
	return saved, saved.Validate()
}

// At startup use the last requested settings, including an interrupted apply.
func (p *JournalPolicy) Ensure(ctx context.Context) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	saved, err := p.Settings()
	if err != nil {
		return err
	}
	return p.apply(ctx, saved)
}

func (p *JournalPolicy) Save(ctx context.Context, settings JournalRetention) error {
	if err := settings.Validate(); err != nil {
		return err
	}
	if !p.mu.TryLock() {
		return lock.ErrBusy
	}
	defer p.mu.Unlock()
	info, err := os.Lstat(filepath.Join(p.dir, "40-jeego-retention.conf"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if info != nil && info.Mode()&os.ModeSymlink != 0 {
		return errors.New("la configuration de rétention est gérée par un lien local")
	}
	// Persist the intent first. A failed reload can be retried with the same input.
	if err := atomicfile.WriteJSON(filepath.Join(p.stateDir, "journal-retention.json"), settings); err != nil {
		return err
	}
	return p.apply(ctx, settings)
}

type JournalRetentionStatus struct {
	JournalRetention
	Pending  bool `json:"pending"`
	Editable bool `json:"editable"`
}

func (p *JournalPolicy) Status(editable bool) (JournalRetentionStatus, error) {
	settings, err := p.Settings()
	if err != nil {
		return JournalRetentionStatus{}, errors.New("Réglages de conservation illisibles")
	}
	pending, err := p.Pending(settings)
	if err != nil {
		return JournalRetentionStatus{}, errors.New("État de la conservation illisible")
	}
	return JournalRetentionStatus{settings, pending, editable}, nil
}

func (p *JournalPolicy) Pending(settings JournalRetention) (bool, error) {
	applied, err := os.ReadFile(filepath.Join(p.stateDir, "journal-retention.applied"))
	if errors.Is(err, os.ErrNotExist) {
		return true, nil
	}
	return string(applied) != settings.dropIn()+journalSyslog, err
}

func (p *JournalPolicy) apply(ctx context.Context, settings JournalRetention) error {
	journalRetention := settings.dropIn()
	appliedPath := filepath.Join(p.stateDir, "journal-retention.applied")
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
		path := filepath.Join(p.dir, dropIn.name)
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
		if err := os.MkdirAll(p.dir, 0755); err != nil {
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
	if err := p.run(ctx, "systemctl", "restart", "systemd-journald.service"); err != nil {
		return err
	}
	if err := p.run(ctx, "journalctl", "--flush"); err != nil {
		return err
	}
	// Rotation also triggers journald's vacuum using the effective local policy.
	if err := p.run(ctx, "journalctl", "--rotate"); err != nil {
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

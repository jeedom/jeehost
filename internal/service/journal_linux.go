package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jeedom/jeehost/internal/atomicfile"
	"github.com/jeedom/jeehost/internal/lock"
	"github.com/jeedom/jeehost/internal/logs"
)

const journalConfigDir = "/etc/systemd/journald.conf.d"

const retentionTemplate = `# Géré par Jeehost. Utilisez un fichier séparé pour les réglages locaux.
[Journal]
Storage=persistent
MaxRetentionSec=%s
MaxFileSec=%s
SystemMaxUse=%dM
SystemKeepFree=512M
RuntimeMaxUse=32M
MaxLevelStore=%s
`

const journalSyslog = `# Géré par Jeehost. Le journal système est conservé dans journald.
[Journal]
ForwardToSyslog=no
`

const defaultJournalLevel = "notice"

var journalLevels = map[string]slog.Level{
	"debug": slog.LevelDebug, "info": slog.LevelInfo, "notice": logs.LevelNotice,
	"warning": slog.LevelWarn, "err": slog.LevelError,
}

type JournalRetention struct {
	Level  string `json:"level,omitempty"`
	Hours  int    `json:"hours"`
	MaxMiB int    `json:"max_mib"`
}

func (s JournalRetention) Validate() error {
	if _, ok := journalLevels[s.Level]; s.Level != "" && !ok {
		return errors.New("niveau de conservation du journal invalide")
	}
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
	if s.Level == "" {
		s.Level = defaultJournalLevel
	}
	return fmt.Sprintf(retentionTemplate, duration(s.Hours), duration(min(s.Hours, 24)), s.MaxMiB, s.Level)
}

type JournalPolicy struct {
	dir, stateDir, runtimeDir string
	changed                   chan struct{}
	run                       func(context.Context, string, ...string) error
	mu                        sync.Mutex
	emission                  atomic.Pointer[journalState]
}

// OpenJournalPolicy loads the emission threshold before the first daemon log.
func OpenJournalPolicy(stateDir string) (*JournalPolicy, error) {
	p := &JournalPolicy{dir: journalConfigDir, stateDir: stateDir, run: RunCommand, runtimeDir: "/run/systemd/journald.conf.d", changed: make(chan struct{}, 1)}
	state, err := p.readState()
	if err == nil {
		p.setEmission(state)
	}
	return p, err
}

func (p *JournalPolicy) setEmission(state journalState) {
	if !state.verboseActive(time.Now()) {
		state.VerboseUntil = nil
	}
	p.emission.Store(&state)
}

// Level implements slog.Leveler without disk access or waiting on a journald reload.
func (p *JournalPolicy) Level() slog.Level {
	state := p.emission.Load()
	if state == nil {
		return journalLevels[defaultJournalLevel]
	}
	if state.VerboseUntil != nil && state.verboseActive(time.Now()) {
		return slog.LevelDebug
	}
	return journalLevels[state.Level]
}

type journalState struct {
	JournalRetention
	VerboseUntil *time.Time `json:"verbose_until,omitempty"`
}

func (p *JournalPolicy) readState() (journalState, error) {
	var saved journalState
	err := atomicfile.ReadJSON(filepath.Join(p.stateDir, "journal-retention.json"), &saved)
	if errors.Is(err, os.ErrNotExist) {
		return journalState{JournalRetention: JournalRetention{Hours: 168, MaxMiB: 128, Level: defaultJournalLevel}}, nil
	}
	if err != nil {
		return saved, err
	}
	if saved.Level == "" {
		saved.Level = defaultJournalLevel
	}
	return saved, saved.Validate()
}

func (p *JournalPolicy) Save(ctx context.Context, settings JournalRetention) error {
	if err := settings.Validate(); err != nil {
		return err
	}
	return p.change(ctx, func(state *journalState) {
		// Previous API clients only send duration and size.
		if settings.Level == "" {
			settings.Level = state.Level
		}
		state.JournalRetention = settings
	})
}

func (p *JournalPolicy) change(ctx context.Context, edit func(*journalState)) error {
	if !p.mu.TryLock() {
		return lock.ErrBusy
	}
	defer p.mu.Unlock()
	info, err := os.Lstat(filepath.Join(p.dir, "40-jeehost-retention.conf"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if info != nil && info.Mode()&os.ModeSymlink != 0 {
		return errors.New("la configuration de rétention est gérée par un lien local")
	}
	state, err := p.readState()
	if err != nil {
		return err
	}
	previous := state
	edit(&state)
	// Persist changes before applying them. A repeated request can still retry
	// a failed reload without writing the same settings to flash again.
	if state != previous {
		if err := atomicfile.WriteJSON(filepath.Join(p.stateDir, "journal-retention.json"), state); err != nil {
			return err
		}
	}
	p.setEmission(state)
	select {
	case p.changed <- struct{}{}:
	default:
	}
	active := state.verboseActive(time.Now())
	if err := p.apply(ctx, state, active); err != nil {
		return err
	}
	if !active && state.VerboseUntil != nil {
		return p.clearDeadline(state)
	}
	return nil
}

func (p *JournalPolicy) clearDeadline(state journalState) error {
	state.VerboseUntil = nil
	return atomicfile.WriteJSON(filepath.Join(p.stateDir, "journal-retention.json"), state)
}

type JournalRetentionStatus struct {
	JournalRetention
	VerboseUntil *time.Time `json:"verbose_until,omitempty"`
	Pending      bool       `json:"pending"`
	Editable     bool       `json:"editable"`
}

func (p *JournalPolicy) Status(editable bool) (JournalRetentionStatus, error) {
	state, err := p.readState()
	if err != nil {
		return JournalRetentionStatus{}, errors.New("Réglages de conservation illisibles")
	}
	applied, err := os.ReadFile(filepath.Join(p.stateDir, "journal-retention.applied"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return JournalRetentionStatus{}, errors.New("État de la conservation illisible")
	}
	return JournalRetentionStatus{JournalRetention: state.JournalRetention, VerboseUntil: state.VerboseUntil, Pending: string(applied) != state.policy(state.verboseActive(time.Now())), Editable: editable}, nil
}

func (s journalState) policy(active bool) string {
	policy := s.dropIn() + journalSyslog
	if active {
		policy += journalVerbose
	}
	return policy
}

func (p *JournalPolicy) apply(ctx context.Context, state journalState, active bool) error {
	journalRetention := state.dropIn()
	appliedPath := filepath.Join(p.stateDir, "journal-retention.applied")
	applied, err := os.ReadFile(appliedPath)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	policy := state.policy(active)
	pending := string(applied) != policy
	for _, dropIn := range []struct{ name, contents string }{
		{"40-jeehost-retention.conf", journalRetention},
		// Debian's vendor syslog.conf sorts after numeric drop-ins.
		{"zz-jeehost-syslog.conf", journalSyslog},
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
	verboseChanged, err := p.syncVerboseDropIn(active, appliedPath)
	if err != nil {
		return err
	}
	if !pending && !verboseChanged {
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

package update

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jeedom/jeehost/internal/atomicfile"
	"github.com/jeedom/jeehost/internal/lock"
	"github.com/jeedom/jeehost/internal/tasks"
)

const automaticInterval = 7 * 24 * time.Hour
const automaticGrace = 5 * time.Minute
const automaticReleaseAge = 48 * time.Hour
const upToDateMessage = "Jeehost est à jour."

type automaticState struct {
	SchemaVersion   int        `json:"schema_version"`
	Enabled         bool       `json:"enabled"`
	BootID          string     `json:"boot_id,omitempty"`
	NextCheckAt     *time.Time `json:"next_check_at,omitempty"`
	LastCheckAt     *time.Time `json:"last_check_at,omitempty"`
	Message         string     `json:"message,omitempty"`
	Error           string     `json:"error,omitempty"`
	BlockedVersions []string   `json:"blocked_versions,omitempty"`
}

type AutomaticStatus struct {
	Enabled         bool       `json:"enabled"`
	Reason          string     `json:"reason,omitempty"`
	NextCheckAt     *time.Time `json:"next_check_at,omitempty"`
	LastCheckAt     *time.Time `json:"last_check_at,omitempty"`
	Message         string     `json:"message,omitempty"`
	Error           string     `json:"error,omitempty"`
	BlockedVersions []string   `json:"blocked_versions,omitempty"`
}

type Automatic struct {
	Controller *WebController
	Now        func() time.Time
	BootID     func() (string, error)
	Ready      func() bool
	notBefore  time.Time
}

var automaticBootPattern = regexp.MustCompile(`^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$`)

func newAutomatic(c *WebController) *Automatic {
	return &Automatic{Controller: c, Now: time.Now, notBefore: time.Now().Add(automaticGrace), BootID: func() (string, error) {
		b, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
		id := strings.TrimSpace(string(b))
		if err != nil || !automaticBootPattern.MatchString(id) {
			return "", errors.New("identifiant de démarrage Linux inaccessible")
		}
		return id, nil
	}}
}

func readAutomatic(stateDir string) (automaticState, error) {
	var s automaticState
	err := atomicfile.ReadJSON(filepath.Join(stateDir, "automatic-update.json"), &s)
	if errors.Is(err, os.ErrNotExist) {
		return automaticState{SchemaVersion: 1, Enabled: true}, nil
	}
	if err != nil {
		return s, err
	}
	if s.SchemaVersion != 1 || s.BootID != "" && !automaticBootPattern.MatchString(s.BootID) || len(s.BlockedVersions) > 100 {
		return s, errors.New("état des mises à jour automatiques invalide ; fichier conservé")
	}
	for _, version := range s.BlockedVersions {
		if _, err := parseVersion(version); err != nil {
			return s, errors.New("version bloquée invalide ; fichier conservé")
		}
	}
	// Older versions saved the success message even when the lookup failed.
	if s.Error != "" && s.Message == upToDateMessage {
		s.Message = ""
	}
	return s, nil
}

// Shared by the service and detached worker; never remove or replace the lock.
func editAutomatic(stateDir, runtimeDir string, edit func(*automaticState) error) error {
	l, err := lock.Acquire(filepath.Join(runtimeDir, "automatic-update.lock"))
	if err != nil {
		return err
	}
	defer l.Close()
	s, err := readAutomatic(stateDir)
	if err != nil {
		return err
	}
	if err := edit(&s); err != nil {
		return err
	}
	return atomicfile.WriteJSON(filepath.Join(stateDir, "automatic-update.json"), s)
}

func (a *Automatic) paths() (string, string) {
	return filepath.Dir(a.Controller.Tasks.Dir), filepath.Dir(a.Controller.Tasks.LockPath)
}

// A successful stable lookup resolves a previous check error, not a launch
// failure (which has an installation message). Keep the automatic schedule.
func (a *Automatic) clearCheckError() error {
	stateDir, runtimeDir := a.paths()
	s, err := readAutomatic(stateDir)
	if err != nil || s.Error == "" || s.Message != "" {
		return err
	}
	return editAutomatic(stateDir, runtimeDir, func(s *automaticState) error {
		if s.Message == "" {
			s.Error = ""
		}
		return nil
	})
}

func (a *Automatic) Status() AutomaticStatus {
	stateDir, _ := a.paths()
	s, err := readAutomatic(stateDir)
	status := AutomaticStatus{Enabled: s.Enabled, NextCheckAt: s.NextCheckAt, LastCheckAt: s.LastCheckAt,
		Message: s.Message, Error: storedUpdateError(s.Error), BlockedVersions: s.BlockedVersions}
	if status.Error != "" {
		status.Message = ""
	}
	channel, channelErr := ReadChannel(stateDir)
	switch {
	case err != nil:
		status.Enabled, status.Reason = false, err.Error()
	case channelErr != nil:
		status.Reason = channelErr.Error()
	case a.Controller.Reason != "":
		status.Reason = a.Controller.Reason
	case channel != Stable:
		status.Reason = "Suspendues sur le canal bêta."
	case a.Ready != nil && !a.Ready():
		status.Reason = "En attente de la fin des opérations et d’un état valide."
	}
	return status
}

func (c *WebController) SetAutomatic(enabled bool) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.Reason != "" {
		return errors.New(c.Reason)
	}
	op, err := lock.Acquire(c.Tasks.LockPath)
	if err != nil {
		return err
	}
	defer op.Close()
	stateDir, runtimeDir := c.Automatic.paths()
	return editAutomatic(stateDir, runtimeDir, func(s *automaticState) error {
		if enabled && !s.Enabled {
			next := c.Automatic.Now().UTC().Add(automaticGrace)
			s.NextCheckAt = &next
		}
		s.Enabled = enabled
		return nil
	})
}

func automaticEligible(s automaticState, r Result, now time.Time) error {
	if !s.Enabled {
		return errors.New("mises à jour automatiques désactivées")
	}
	v, err := parseVersion(r.Latest)
	if err != nil || len(v.pre) != 0 {
		return errors.New("seules les versions stables sont installées automatiquement")
	}
	if slices.Contains(s.BlockedVersions, r.Latest) {
		return errors.New("version " + r.Latest + " bloquée après une tentative interrompue ou en échec ; installation manuelle possible")
	}
	if r.PublishedAt == nil || r.PublishedAt.IsZero() || now.Before(r.PublishedAt.Add(automaticReleaseAge)) {
		return errors.New("version en attente de 48 h depuis sa publication")
	}
	return nil
}

// Called under the common operation lock, again immediately before replacement.
func (u Updater) automaticPolicy(r Result, begin bool) error {
	channel, err := ReadChannel(u.StateDir)
	if err != nil {
		return err
	}
	if channel != Stable {
		return errors.New("mise à jour automatique suspendue sur le canal bêta")
	}
	now := time.Now()
	if u.Now != nil {
		now = u.Now()
	}
	check := func(s *automaticState) error {
		if err := automaticEligible(*s, r, now); err != nil {
			return err
		}
		if begin {
			if len(s.BlockedVersions) >= 100 {
				return errors.New("trop de versions bloquées ; intervention manuelle requise")
			}
			s.BlockedVersions = append(s.BlockedVersions, r.Latest)
			s.Message = "Tentative automatique vers " + r.Latest + " ; cette version restera bloquée en cas d’échec."
		}
		return nil
	}
	if begin {
		return editAutomatic(u.StateDir, u.RuntimeDir, check)
	}
	s, err := readAutomatic(u.StateDir)
	if err != nil {
		return err
	}
	return check(&s)
}

func (a *Automatic) Run(ctx context.Context, report func(error)) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		if err := a.Tick(ctx); err != nil && ctx.Err() == nil && !errors.Is(err, lock.ErrBusy) {
			report(err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// A single background loop calls Tick; no network or disk polling per browser.
func (a *Automatic) Tick(ctx context.Context) error {
	c := a.Controller
	if c.Reason != "" || a.Ready != nil && !a.Ready() {
		return nil
	}
	stateDir, runtimeDir := a.paths()
	now := a.Now().UTC()
	bootID, err := a.BootID()
	if err != nil {
		return err
	}
	s, err := readAutomatic(stateDir)
	if err != nil {
		return err
	}
	if s.BootID != bootID || s.NextCheckAt == nil {
		if err := editAutomatic(stateDir, runtimeDir, func(s *automaticState) error {
			s.BootID = bootID
			next := now.Add(automaticGrace)
			s.NextCheckAt = &next
			return nil
		}); err != nil {
			return err
		}
		return nil
	}
	if !s.Enabled || now.Before(*s.NextCheckAt) || now.Before(a.notBefore) {
		return nil
	}
	channel, err := ReadChannel(stateDir)
	if err != nil || channel != Stable {
		return err
	}
	c.mu.Lock()
	if c.state.State == "checking" {
		c.mu.Unlock()
		return lock.ErrBusy
	}
	busy, err := c.Launcher.Busy(ctx)
	if err != nil || busy {
		c.mu.Unlock()
		return err
	}
	previous := c.state
	c.state = WebStatus{State: "checking", Channel: Stable}
	c.mu.Unlock()
	var result Result
	install := false
	checkCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	_, checkErr := c.Tasks.Run(checkCtx, "self-update-check", func(ctx context.Context, p *tasks.Progress) error {
		// Revalidate after acquiring the common lock; busy operations leave the
		// due date untouched and will be retried on the next minute.
		channel, err := ReadChannel(stateDir)
		if err != nil || channel != Stable || a.Ready != nil && !a.Ready() {
			return err
		}
		if err := editAutomatic(stateDir, runtimeDir, func(s *automaticState) error {
			if !s.Enabled {
				return lock.ErrBusy
			}
			next := now.Add(automaticInterval)
			s.LastCheckAt, s.NextCheckAt = &now, &next
			s.Message, s.Error = "", ""
			return nil
		}); err != nil {
			return err
		}
		if err := p.Step("Recherche automatique de la dernière version stable de Jeehost"); err != nil {
			return err
		}
		result, err = c.CheckVersion(ctx, Stable)
		var message string
		persistErr := editAutomatic(stateDir, runtimeDir, func(s *automaticState) error {
			if err != nil {
				next := now.Add(time.Hour)
				s.NextCheckAt, s.Error, s.Message = &next, err.Error(), ""
				return nil
			}
			message = upToDateMessage
			if result.Available {
				if policy := automaticEligible(*s, result, now); policy != nil {
					message = policy.Error()
				} else {
					install = true
					message = "Installation automatique de Jeehost " + result.Latest + " prévue."
				}
			}
			s.Message = message
			return nil
		})
		if err != nil || persistErr != nil {
			return errors.Join(err, persistErr)
		}
		return p.Step(message)
	})
	c.mu.Lock()
	defer c.mu.Unlock()
	if errors.Is(checkErr, lock.ErrBusy) {
		c.state = previous
		return checkErr
	}
	if checkErr == nil && result.Current == "" {
		c.state = previous
		return nil
	}
	c.state = WebStatus{State: "current", Channel: Stable, Result: result, CheckedAt: &now}
	if result.Available {
		c.state.State = "available"
	}
	if checkErr != nil {
		c.state.State, c.state.Error = "error", checkErr.Error()
		return checkErr
	}
	if !install {
		return nil
	}
	_, err = c.startLocked(ctx, result.Latest, Stable, true)
	if err != nil {
		// A mutation can win the handoff to the independent unit. Retry soon
		// without changing the persisted last-control date.
		persistErr := editAutomatic(stateDir, runtimeDir, func(s *automaticState) error {
			next := now.Add(time.Minute)
			if !errors.Is(err, lock.ErrBusy) {
				next = now.Add(time.Hour)
				s.Error = err.Error()
			}
			s.NextCheckAt = &next
			return nil
		})
		return errors.Join(err, persistErr)
	}
	return nil
}

package cellular

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/jeedom/jeehost/internal/atomicfile"
	"github.com/jeedom/jeehost/internal/lock"
	"github.com/jeedom/jeehost/internal/tasks"
)

const internetRecoveryLimit = 3
const internetStablePeriod = 10 * time.Minute

// Separate from cellular.json so an older binary can still read its configuration.
// Charge an attempt before disconnecting, including if Jeehost is killed afterwards.
type internetRecovery struct {
	SchemaVersion int       `json:"schema_version"`
	UUID          string    `json:"uuid"`
	Attempts      int       `json:"attempts"`
	NextAttempt   time.Time `json:"next_attempt,omitempty"`
	Pending       bool      `json:"pending,omitempty"`
}

func (m *Manager) internetRecoveryPath() string {
	return filepath.Join(filepath.Dir(m.Tasks.Dir), "cellular-recovery.json")
}

func (m *Manager) loadInternetRecovery(uuid string) (internetRecovery, error) {
	fresh := internetRecovery{SchemaVersion: 1, UUID: uuid}
	var s internetRecovery
	err := atomicfile.ReadJSON(m.internetRecoveryPath(), &s)
	if errors.Is(err, os.ErrNotExist) {
		return fresh, nil
	}
	if err != nil || s.SchemaVersion != 1 || !uuidPattern.MatchString(s.UUID) || s.Attempts < 0 || s.Attempts > internetRecoveryLimit || s.Attempts > 0 && s.NextAttempt.IsZero() {
		return s, errors.New("suivi des reconnexions 4G invalide ; enregistrez de nouveau le secours")
	}
	if s.UUID != uuid {
		return fresh, nil
	}
	return s, nil
}

func (m *Manager) resetInternetRecovery(uuid string) error {
	return atomicfile.WriteJSON(m.internetRecoveryPath(), internetRecovery{SchemaVersion: 1, UUID: uuid})
}

func (m *Manager) observeInternet(uuid string, online bool) (failures int, stable bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.Now()
	if m.internetUUID != uuid || now.Before(m.internetCheckedAt) || now.Sub(m.internetCheckedAt) > 90*time.Second {
		m.internetUUID, m.internetFailures, m.internetHealthySince = uuid, 0, time.Time{}
	}
	m.internetCheckedAt = now
	if !online {
		m.internetFailures = min(m.internetFailures+1, 3)
		m.internetHealthySince = time.Time{}
	} else {
		m.internetFailures = 0
		if m.internetHealthySince.IsZero() || now.Before(m.internetHealthySince) {
			m.internetHealthySince = now
		}
		stable = now.Sub(m.internetHealthySince) >= internetStablePeriod
	}
	return m.internetFailures, stable
}

func (m *Manager) recoveryAllowed(expected *state) (bool, error) {
	if enabled, err := m.internetCheckEnabled(); err != nil || !enabled {
		return false, err
	}
	current, err := m.load()
	return err == nil && current != nil && current.Enabled && !current.PINPending && current.UUID == expected.UUID && current.Device == expected.Device && current.SIM == expected.SIM && current.Request == expected.Request && (m.Blocked == nil || !m.Blocked()), err
}

func (m *Manager) recoverInternet(ctx context.Context, expected *state) {
	r, err := m.loadInternetRecovery(expected.UUID)
	if err != nil {
		m.note("error", err.Error())
		return
	}
	if r.Attempts >= internetRecoveryLimit {
		m.note("error", "Internet 4G indisponible après trois reconnexions ; vérifiez le modem puis enregistrez de nouveau le secours.")
		return
	}
	if m.Now().Before(r.NextAttempt) {
		return
	}
	_, err = m.Tasks.StartWhen(ctx, "cellular-internet-recovery", func() (bool, error) {
		allowed, err := m.recoveryAllowed(expected)
		if err != nil || !allowed {
			return allowed, err
		}
		checkCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		_, err = m.recoveryModem(checkCtx, expected)
		return err == nil, err
	}, func(ctx context.Context, p *tasks.Progress) (result error) {
		defer func() {
			if result != nil {
				m.note("error", result.Error())
			}
		}()
		ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		if m.legacy(ctx) {
			return errors.New("gestionnaire LTE historique actif ; reconnexion 4G suspendue")
		}
		current, err := m.load()
		if err != nil || current == nil {
			return err
		}
		r, err := m.loadInternetRecovery(current.UUID)
		if err != nil || r.Attempts >= internetRecoveryLimit || m.Now().Before(r.NextAttempt) {
			return err
		}
		active, err := m.device(ctx, current)
		if err != nil {
			return err
		}
		if active != "" {
			if err := m.checkCandidate(ctx, current, active); err == nil {
				m.observeInternet(current.UUID, true)
				return p.Step("Internet 4G à nouveau disponible ; reconnexion inutile")
			} else if current.NeedsApply || !errors.Is(err, errNoInternet) {
				return err
			}
		}
		d, err := m.recoveryModem(ctx, current)
		if err != nil {
			return err
		}
		r.Attempts++
		r.NextAttempt = m.Now().Add(time.Duration(1<<r.Attempts) * time.Minute)
		r.Pending = true
		if err := atomicfile.WriteJSON(m.internetRecoveryPath(), r); err != nil {
			return err
		}
		if err := p.Step(fmt.Sprintf("Reconnexion Internet 4G %d/%d", r.Attempts, internetRecoveryLimit)); err != nil {
			return err
		}
		if active != "" {
			if _, err := m.nm(ctx, "connection", "down", "uuid", current.UUID); err != nil {
				return err
			}
		}
		// Disconnecting can change the SIM state. Never retry a PIN in this path.
		d, err = m.modem(ctx, d.Path)
		if err != nil {
			return err
		}
		if d.Identifier != current.Device || d.Unlock != "none" || d.SIM == "" || d.SIM != current.SIM {
			return errors.New("reconnexion 4G suspendue : la SIM ou son déverrouillage a changé")
		}
		if err := m.activate(ctx, current, d, false); err != nil {
			return err
		}
		active, err = m.device(ctx, current)
		if err != nil {
			return err
		}
		if err := m.checkCandidate(ctx, current, active); err != nil {
			return err
		}
		r.Pending = false
		if err := atomicfile.WriteJSON(m.internetRecoveryPath(), r); err != nil {
			return err
		}
		m.observeInternet(current.UUID, true)
		m.Refresh(ctx)
		phase := "standby"
		if current.Fallback {
			phase = "fallback"
		}
		m.note(phase, "")
		return p.Step("Connexion Internet 4G rétablie")
	})
	if err != nil && !errors.Is(err, lock.ErrBusy) {
		m.note("error", err.Error())
	}
}

func (m *Manager) recoveryModem(ctx context.Context, s *state) (Modem, error) {
	ds, err := m.modems(ctx)
	if err != nil {
		return Modem{}, err
	}
	d, err := findModem(ds, "", s.Device)
	if err != nil {
		return Modem{}, err
	}
	if d.Unlock != "none" || d.SIM == "" || d.SIM != s.SIM {
		return Modem{}, errors.New("reconnexion 4G suspendue : vérifiez la SIM et son déverrouillage")
	}
	return d, nil
}

func (m *Manager) rearmInternetRecovery(ctx context.Context, expected *state) {
	r, err := m.loadInternetRecovery(expected.UUID)
	if err != nil || r.Attempts == 0 {
		return
	}
	_, err = m.Tasks.StartWhen(ctx, "cellular-recovery-rearm", func() (bool, error) {
		return m.recoveryAllowed(expected)
	}, func(ctx context.Context, p *tasks.Progress) error {
		active, err := m.device(ctx, expected)
		if err != nil || active == "" {
			return err
		}
		if err := m.checkInternet(ctx, active); err != nil {
			return err
		}
		if err := m.resetInternetRecovery(expected.UUID); err != nil {
			return err
		}
		return p.Step("Internet 4G stable depuis dix minutes ; reconnexions de nouveau autorisées")
	})
	if err != nil && !errors.Is(err, lock.ErrBusy) {
		m.note("error", err.Error())
	}
}

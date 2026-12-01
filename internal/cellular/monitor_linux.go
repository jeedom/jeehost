package cellular

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jeedom/jeego/internal/lock"
	"github.com/jeedom/jeego/internal/tasks"
)

// Tick est appelé par la boucle réseau indépendante du navigateur. Toutes les
// modifications passent par les tâches, y compris après un redémarrage ; aucune
// commande shell/réseau n'est lancée sans opt-in.
func (m *Manager) Tick(ctx context.Context) {
	if ctx.Err() != nil || (m.Blocked != nil && m.Blocked()) {
		return
	}
	s, err := m.load()
	if err != nil {
		m.note("error", err.Error())
		return
	}
	if s == nil {
		return
	}
	if !s.Enabled {
		if s.NeedsApply {
			_, err := m.Tasks.StartWhen(ctx, "cellular-disable", func() (bool, error) {
				current, err := m.load()
				return err == nil && current != nil && current.UUID == s.UUID && !current.Enabled && current.NeedsApply, err
			}, m.DisableWork())
			if err != nil && !errors.Is(err, lock.ErrBusy) {
				m.note("error", err.Error())
			}
		}
		return
	}
	checksInternet, err := m.internetCheckEnabled()
	if err != nil {
		m.note("error", err.Error())
		return
	}
	if s.PINPending {
		m.note("locked", "Vérifiez le PIN puis enregistrez de nouveau la configuration ; aucune nouvelle tentative automatique.")
		return
	}
	serviceCtx := ctx
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	var ok bool
	if !checksInternet {
		if m.PrimaryRoute == nil {
			m.note("error", "état des routes principales indisponible")
			return
		}
		ok, err = m.PrimaryRoute(ctx)
	} else if m.PrimaryInternet != nil {
		ok, err = m.PrimaryInternet(ctx)
	} else {
		var dns []string
		dns, err = m.primary(ctx, s.Request.Primary)
		if err == nil {
			ok = m.Probe(ctx, s.Request.Primary, dns)
		}
	}
	if err != nil {
		m.note("error", err.Error())
		return
	}
	now := m.Now()
	m.mu.Lock()
	want := s.Fallback
	switch {
	case !checksInternet:
		m.failures, m.healthySince = 0, time.Time{}
		m.internetFailures, m.internetHealthySince, m.internetCheckedAt = 0, time.Time{}, time.Time{}
		want = !ok
	case ok:
		m.failures = 0
		if m.healthySince.IsZero() {
			m.healthySince = now
		}
		if now.Sub(m.healthySince) >= 2*time.Minute {
			want = false
		}
	default:
		m.failures++
		m.healthySince = time.Time{}
		if m.failures >= 3 {
			want = true
		}
	}
	retry := m.lastAttempt.IsZero() || now.Sub(m.lastAttempt) >= time.Minute
	m.mu.Unlock()
	device, err := m.device(ctx, s)
	if err != nil {
		m.note("error", err.Error())
		return
	}
	if checksInternet && device == "" {
		recovery, err := m.loadInternetRecovery(s.UUID)
		if err != nil {
			m.note("error", err.Error())
			return
		}
		if recovery.Pending {
			// A failed/interrupted reconnect must not escape its persisted budget
			// through the ordinary disconnected-device reconciliation below.
			m.recoverInternet(serviceCtx, s)
			return
		}
	}
	if checksInternet && want && device != "" {
		internetErr := m.checkInternet(ctx, device)
		failures, stable := m.observeInternet(s.UUID, internetErr == nil)
		if internetErr != nil {
			if failures >= 3 && ctx.Err() == nil {
				m.recoverInternet(serviceCtx, s)
			} else {
				m.note("error", internetErr.Error())
			}
			return
		}
		if stable {
			m.rearmInternetRecovery(serviceCtx, s)
		}
	}
	if want == s.Fallback && device != "" && !s.NeedsApply {
		if want {
			m.note("fallback", "")
		} else {
			m.note("standby", "")
		}
		return
	}
	if !retry {
		return
	}
	// Recheck opt-in and configuration under the shared lock before any command.
	task, err := m.Tasks.StartWhen(serviceCtx, "cellular-reconcile", func() (bool, error) {
		enabled, err := m.internetCheckEnabled()
		if err != nil || enabled != checksInternet {
			return false, err
		}
		current, err := m.load()
		return err == nil && current != nil && current.Enabled && !current.PINPending && current.UUID == s.UUID && current.Request == s.Request && (m.Blocked == nil || !m.Blocked()), err
	}, func(ctx context.Context, p *tasks.Progress) (resultErr error) {
		defer func() {
			if resultErr != nil {
				m.note("error", resultErr.Error())
			}
		}()
		if m.legacy(ctx) {
			return errors.New("gestionnaire LTE historique actif ; secours Jeego suspendu")
		}
		current, err := m.load()
		if err != nil || current == nil {
			return err
		}
		if !checksInternet {
			primary, err := m.PrimaryRoute(ctx)
			if err != nil {
				return err
			}
			want = !primary
		}
		ds, err := m.modems(ctx)
		if err != nil {
			return err
		}
		d, err := findModem(ds, "", current.Device)
		if err != nil {
			return err
		}
		active, err := m.device(ctx, current)
		if err != nil {
			return err
		}
		if active == "" {
			if err := p.Step("Reconnexion du modem de secours"); err != nil {
				return err
			}
			if err := m.activate(ctx, current, d, false); err != nil {
				m.note("error", err.Error())
				return err
			}
			active, err = m.device(ctx, current)
			if err != nil || active == "" {
				return errors.New("interface 4G indisponible après connexion")
			}
		}
		if checksInternet && want {
			if err := m.checkInternet(ctx, active); err != nil {
				return err
			}
		}
		if current.Fallback != want || current.NeedsApply {
			current.Fallback = want
			current.NeedsApply = true
			if err := m.save(current); err != nil {
				return err
			}
			if err := m.priority(ctx, current); err != nil {
				m.note("error", err.Error())
				return err
			}
		}
		m.Refresh(ctx)
		if want {
			m.note("fallback", "")
			return p.Step("Internet utilise le secours 4G ; réseau local conservé")
		}
		m.note("standby", "")
		return p.Step("Connexion principale rétablie ; 4G en attente")
	})
	if err != nil && !errors.Is(err, lock.ErrBusy) {
		m.note("error", err.Error())
	}
	if err == nil && task.ID != "" {
		m.mu.Lock()
		m.lastAttempt = now
		m.mu.Unlock()
	}
}

func (m *Manager) internetCheckEnabled() (bool, error) {
	if m.InternetCheckEnabled == nil {
		return true, nil
	}
	return m.InternetCheckEnabled()
}

// Check the IP interface, which may differ from the modem's control device.
func (m *Manager) checkInternet(ctx context.Context, device string) error {
	if enabled, err := m.internetCheckEnabled(); err != nil {
		return err
	} else if !enabled {
		return errors.New("contrôle Internet désactivé")
	}
	ipDevice, err := m.ipDevice(ctx, device)
	if err != nil {
		return err
	}
	raw, err := m.nm(ctx, "--get-values", "IP4.DNS", "device", "show", device)
	if err != nil || !m.Probe(ctx, ipDevice, strings.Fields(raw)) {
		return errors.New("accès Internet 4G non confirmé ; vérifiez la réception, l’APN et le forfait")
	}
	return nil
}

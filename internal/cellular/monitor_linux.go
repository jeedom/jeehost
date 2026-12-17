package cellular

import (
	"context"
	"errors"
	"net/netip"
	"strings"
	"time"

	"github.com/jeedom/jeehost/internal/lock"
	"github.com/jeedom/jeehost/internal/tasks"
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
	probeFailed := m.internetUUID == s.UUID && m.internetFailures >= 3 && now.Sub(m.internetCheckedAt) <= 90*time.Second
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
	// Standby suppresses the IPv6 default route. A check that needs it must
	// run under the task lock, before promoting the mobile connection.
	checkActive := checksInternet && want && device != ""
	needsRoute := checkActive && !s.Fallback && m.hasIPv6(ctx, device)
	// Keep testing once a minute even if the reconnect budget is exhausted.
	if needsRoute && probeFailed && !retry && !s.NeedsApply {
		m.recoverInternet(serviceCtx, s)
		return
	}
	if checkActive && !needsRoute {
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
			return errors.New("gestionnaire LTE historique actif ; secours Jeehost suspendu")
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
			err := m.checkCandidate(ctx, current, active)
			if !current.NeedsApply && (err == nil || errors.Is(err, errNoInternet)) {
				m.observeInternet(current.UUID, err == nil)
			}
			if err != nil {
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

var errNoInternet = errors.New("accès Internet 4G non confirmé ; vérifiez la réception, l’APN et le forfait")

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
	raw, err := m.nm(ctx, "--mode", "multiline", "--fields", "IP4.DNS,IP6.DNS", "device", "show", device)
	var dns []string
	for _, line := range strings.Split(raw, "\n") {
		key, value, ok := strings.Cut(line, ":")
		if ok && (strings.HasPrefix(key, "IP4.DNS[") || strings.HasPrefix(key, "IP6.DNS[")) {
			dns = append(dns, strings.TrimSpace(value))
		}
	}
	if err != nil || !m.Probe(ctx, ipDevice, dns) {
		return errNoInternet
	}
	return nil
}

func (m *Manager) hasIPv6(ctx context.Context, device string) bool {
	raw, err := m.nm(ctx, "--get-values", "IP6.ADDRESS", "device", "show", device)
	if err != nil {
		return false
	}
	for _, addr := range strings.Fields(raw) {
		prefix, err := netip.ParsePrefix(addr)
		if err == nil && prefix.Addr().Is6() && prefix.Addr().IsGlobalUnicast() {
			return true
		}
	}
	return false
}

// Only called under the task lock. In standby, allow an IPv6 default route
// just for the test, at the existing low priority. Keep the saved profile
// unchanged so reapply (or the next reconciliation after a crash) restores it.
func (m *Manager) checkCandidate(ctx context.Context, s *state, device string) error {
	if s.Fallback || !m.hasIPv6(ctx, device) {
		return m.checkInternet(ctx, device)
	}
	if active, err := m.device(ctx, s); err != nil || active != device {
		return errors.New("connexion 4G modifiée avant le contrôle Internet")
	}
	pending := s.NeedsApply
	s.NeedsApply = true
	if err := m.save(s); err != nil {
		return err
	}
	// Always restore, including after a timeout with an uncertain outcome.
	_, probeErr := m.nm(ctx, "device", "modify", device, "ipv6.never-default", "no")
	if probeErr == nil {
		probeErr = m.checkInternet(ctx, device)
	}
	restoreCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()
	if active, err := m.device(restoreCtx, s); err != nil || active != device {
		return errors.New("connexion 4G modifiée pendant le contrôle Internet")
	}
	if _, err := m.nm(restoreCtx, "device", "reapply", device); err != nil {
		return err
	}
	s.NeedsApply = pending
	return errors.Join(probeErr, m.save(s))
}

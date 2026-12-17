package network

import (
	"context"
	"errors"
	"net/netip"
	"strings"

	"github.com/jeedom/jeehost/internal/tasks"
)

func (m *Manager) setupHealthy(ctx context.Context, s *setupState) bool {
	units, err := m.networkUnits(ctx)
	if err != nil || units[nmUnit].Active != "active" || units[nmUnit].Enabled != "enabled" {
		return false
	}
	for name, u := range units {
		if !setupUnitAllowed(name) {
			continue
		}
		if unitRunning(u) || u.Load != "not-found" && u.Enabled != "masked" {
			return false
		}
	}
	for _, link := range s.Expected {
		if !link.Required {
			continue
		}
		v, err := m.nmDevice(ctx, link.Name)
		if err != nil || !strings.HasPrefix(v["GENERAL.STATE"], "100") || link.UUID != "" && v["GENERAL.CON-UUID"] != link.UUID {
			return false
		}
		addresses := map[string]bool{}
		has4, has6 := false, false
		for _, a := range strings.Fields(v["IP4.ADDRESS"] + " " + v["IP6.ADDRESS"]) {
			if p, e := netip.ParsePrefix(a); e == nil && p.Addr().IsGlobalUnicast() {
				addresses[p.String()] = true
				if p.Addr().Is4() {
					has4 = true
				} else {
					has6 = true
				}
			}
		}
		if len(addresses) == 0 || link.Require4 && !has4 || link.Require6 && !has6 {
			return false
		}
		for _, a := range append(append([]string{}, link.IPv4...), link.IPv6...) {
			p, e := netip.ParsePrefix(a)
			if e != nil || !addresses[p.String()] {
				return false
			}
		}
	}
	return true
}

// The existing safety loop handles migration recovery without a web browser.
func (m *Manager) ReconcileSetup(ctx context.Context) error {
	s, err := m.loadSetup()
	if err != nil || s == nil {
		return err
	}
	if s.Phase == "complete" || s.Phase == "rolled-back" {
		return nil
	}
	boot := m.read("/proc/sys/kernel/random/boot_id")
	if !uuidPattern.MatchString(boot) {
		return errors.New("identité de démarrage réseau indisponible")
	}
	now := m.setupClock()
	var work tasks.Work
	switch s.Phase {
	case "preparing":
		if boot != s.BootID {
			work = func(ctx context.Context, p *tasks.Progress) error {
				return m.rollbackSetup(ctx, s, p, "préparation interrompue par un redémarrage")
			}
		} else {
			if m.CanResumeSetup != nil && !m.CanResumeSetup() {
				return nil
			}
			if now.Before(s.RetryAfter) {
				return nil
			}
			work = m.InstallNetworkManagerWork()
		}
	case "awaiting-reboot":
		if boot == s.BootID {
			return nil
		}
		work = func(ctx context.Context, p *tasks.Progress) error {
			s.Phase = "verifying"
			s.Deadline = m.armDeadline(setupDeadlineKey(s.ID), m.setupMonotonic(), setupGrace)
			s.LastError = ""
			if err := m.saveSetup(s); err != nil {
				return err
			}
			if m.setupHealthy(ctx, s) {
				s.Phase = "complete"
				if err := m.saveSetup(s); err != nil {
					return err
				}
				return p.Step("Migration NetworkManager vérifiée après redémarrage ; anciens gestionnaires bloqués")
			}
			return p.Step("Attente de la connexion NetworkManager ; retour automatique armé")
		}
	case "verifying":
		healthy := m.setupHealthy(ctx, s)
		if !healthy && !m.deadlinePassed(setupDeadlineKey(s.ID), m.setupMonotonic(), s.Deadline) {
			return nil
		}
		work = func(ctx context.Context, p *tasks.Progress) error {
			if healthy && m.setupHealthy(ctx, s) {
				s.Phase = "complete"
				s.LastError = ""
				if err := m.saveSetup(s); err != nil {
					return err
				}
				return p.Step("NetworkManager vérifié ; migration terminée")
			}
			return m.rollbackSetup(ctx, s, p, "connexion NetworkManager non rétablie dans le délai prévu")
		}
	case "rollback":
		if now.Before(s.RetryAfter) {
			return nil
		}
		work = func(ctx context.Context, p *tasks.Progress) error { return m.rollbackSetup(ctx, s, p, s.LastError) }
	}
	if work == nil {
		return nil
	}
	_, err = m.Tasks.StartWhen(ctx, "network-manager-recovery", func() (bool, error) {
		current, e := m.loadSetup()
		return e == nil && current != nil && current.ID == s.ID && current.Phase == s.Phase, e
	}, work)
	return err
}

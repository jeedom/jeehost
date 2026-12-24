package network

import (
	"context"
	"errors"
	"net/netip"
	"strings"
	"time"

	"github.com/jeedom/jeehost/internal/lock"
	"github.com/jeedom/jeehost/internal/tasks"
)

// Own a small chain instead of using the optional xt_comment match. Embedded
// kernels can support Docker/NAT yet lack xt_comment or xt_conntrack; NM's
// legacy shared mode uses the older xt_state match on those same kernels.
func hotspotChain(id string) string {
	return "JEEHOST-HS-" + strings.ReplaceAll(id, "-", "")[:16]
}
func hotspotRules(device, address, id string) ([][]string, error) {
	p, err := netip.ParsePrefix(address)
	if err != nil || !p.Addr().Is4() || p.Bits() != 24 || !interfacePattern.MatchString(device) || !uuidPattern.MatchString(id) {
		return nil, errors.New("règles de partage hotspot invalides")
	}
	network := p.Masked().String()
	chain := hotspotChain(id)
	return [][]string{
		{"-i", device, "-s", network, "-j", chain},
		{"-o", device, "-d", network, "-m", "state", "--state", "ESTABLISHED,RELATED", "-j", chain},
	}, nil
}
func (m *Manager) hotspotFirewallReady(ctx context.Context, device, address, id string) (bool, error) {
	rules, err := hotspotRules(device, address, id)
	if err != nil {
		return false, err
	}
	if _, err := m.Run(ctx, "iptables", "-w", "2", "-S", "DOCKER-USER"); err != nil {
		return ctx.Err() == nil, ctx.Err()
	}
	if _, err := m.Run(ctx, "iptables", "-w", "2", "-C", hotspotChain(id), "-j", "ACCEPT"); err != nil {
		return false, ctx.Err()
	}
	for _, rule := range rules {
		if _, err := m.Run(ctx, "iptables", append([]string{"-w", "2", "-C", "DOCKER-USER"}, rule...)...); err != nil {
			return false, ctx.Err()
		}
	}
	return true, nil
}
func (m *Manager) hotspotForwarding(ctx context.Context, device, address, id string, enable bool) error {
	rules, err := hotspotRules(device, address, id)
	if err != nil {
		return err
	}
	existing, err := m.Run(ctx, "iptables", "-w", "2", "-S", "DOCKER-USER")
	if err != nil {
		return ctx.Err()
	}
	chain := hotspotChain(id)
	if enable {
		if _, err := m.Run(ctx, "iptables", "-w", "2", "-S", chain); err != nil {
			if _, err := m.Run(ctx, "iptables", "-w", "2", "-N", chain); err != nil {
				return err
			}
		}
		if _, err := m.Run(ctx, "iptables", "-w", "2", "-C", chain, "-j", "ACCEPT"); err != nil {
			if _, err := m.Run(ctx, "iptables", "-w", "2", "-A", chain, "-j", "ACCEPT"); err != nil {
				return err
			}
		}
	}
	for _, rule := range rules {
		_, existsErr := m.Run(ctx, "iptables", append([]string{"-w", "2", "-C", "DOCKER-USER"}, rule...)...)
		action := ""
		if enable && existsErr != nil {
			action = "-I"
		}
		if !enable && existsErr == nil {
			action = "-D"
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if action != "" {
			if _, err := m.Run(ctx, "iptables", append([]string{"-w", "2", action, "DOCKER-USER"}, rule...)...); err != nil {
				return err
			}
		}
	}
	// Migrate/remove only rules bearing the exact old ownership tag. No flush,
	// global policy change or deletion of an administrator's matching rule.
	if strings.Contains(existing, "jeehost-hotspot-"+id) {
		network, _ := netip.ParsePrefix(address)
		tag := []string{"-m", "comment", "--comment", "jeehost-hotspot-" + id, "-j", "ACCEPT"}
		legacy := [][]string{
			append([]string{"-i", device, "-s", network.Masked().String()}, tag...),
			append([]string{"-o", device, "-d", network.Masked().String(), "-m", "conntrack", "--ctstate", "ESTABLISHED,RELATED"}, tag...),
		}
		for _, rule := range legacy {
			if _, err := m.Run(ctx, "iptables", append([]string{"-w", "2", "-C", "DOCKER-USER"}, rule...)...); err == nil {
				if _, err := m.Run(ctx, "iptables", append([]string{"-w", "2", "-D", "DOCKER-USER"}, rule...)...); err != nil {
					return err
				}
			}
		}
	}
	if !enable {
		if _, err := m.Run(ctx, "iptables", "-w", "2", "-S", chain); err == nil {
			if _, err := m.Run(ctx, "iptables", "-w", "2", "-C", chain, "-j", "ACCEPT"); err == nil {
				if _, err := m.Run(ctx, "iptables", "-w", "2", "-D", chain, "-j", "ACCEPT"); err != nil {
					return err
				}
			}
			// -X refuses a referenced/nonempty chain, preserving third-party changes.
			if _, err := m.Run(ctx, "iptables", "-w", "2", "-X", chain); err != nil {
				return err
			}
		}
	}
	return ctx.Err()
}

// Reinstall only missing owned rules after a host/Docker restart. Read-only
// checks do not create tasks or journal noise while sharing is healthy.
func (m *Manager) ReconcileHotspot(ctx context.Context) {
	m.reconcileHotspot(ctx, m.wifiProfiles)
}

func (m *Manager) reconcileHotspot(ctx context.Context, wifiProfiles profileReader) {
	serviceCtx := ctx
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	if ctx.Err() != nil || m.Blocked != nil && m.Blocked() {
		return
	}
	if wireless, err := m.hasWirelessInterface(); err != nil || !wireless {
		return
	}
	profiles, err := wifiProfiles(ctx)
	if err != nil {
		m.setNetworkDiagnostic("firewall", err)
		return
	}
	for _, profile := range profiles {
		if !profile.Owned || profile.Mode != "ap" || profile.Device == "" {
			continue
		}
		address := profile.Address
		ready, err := m.hotspotFirewallReady(ctx, profile.Device, address, profile.UUID)
		if err != nil {
			m.setNetworkDiagnostic("firewall", err)
			return
		}
		if ready {
			m.setNetworkDiagnostic("firewall", nil)
			continue
		}
		_, err = m.Tasks.StartWhen(serviceCtx, "network-hotspot-firewall", func() (bool, error) { return m.Blocked == nil || !m.Blocked(), nil }, func(ctx context.Context, p *tasks.Progress) (result error) {
			defer func() { m.setNetworkDiagnostic("firewall", result) }()
			v, err := m.nmDevice(ctx, profile.Device)
			if err != nil || v["GENERAL.CON-UUID"] != profile.UUID || !strings.HasPrefix(v["GENERAL.STATE"], "100") {
				return errors.New("hotspot modifié avant la reprise du partage")
			}
			if err := m.hotspotForwarding(ctx, profile.Device, address, profile.UUID, true); err != nil {
				return err
			}
			return p.Step("Partage du hotspot rétabli après démarrage de Docker")
		})
		if err != nil && !errors.Is(err, lock.ErrBusy) {
			m.setNetworkDiagnostic("firewall", err)
		}
		return
	}
	m.setNetworkDiagnostic("firewall", nil)
}

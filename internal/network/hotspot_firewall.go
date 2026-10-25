package network

import (
	"context"
	"errors"
	"net/netip"
	"os"
	"strings"
	"time"

	"github.com/jeedom/jeego/internal/lock"
	"github.com/jeedom/jeego/internal/tasks"
)

// Docker's default FORWARD DROP can block an otherwise working NM hotspot.
// Use its documented user chain; never flush rules or change a global policy.
func hotspotRules(device, address, id string) ([][]string, error) {
	p, err := netip.ParsePrefix(address)
	if err != nil || !p.Addr().Is4() || p.Bits() != 24 || !interfacePattern.MatchString(device) || !uuidPattern.MatchString(id) {
		return nil, errors.New("règles de partage hotspot invalides")
	}
	network := p.Masked().String()
	tag := []string{"-m", "comment", "--comment", "jeego-hotspot-" + id, "-j", "ACCEPT"}
	return [][]string{
		append([]string{"-i", device, "-s", network}, tag...),
		append([]string{"-o", device, "-d", network, "-m", "conntrack", "--ctstate", "ESTABLISHED,RELATED"}, tag...),
	}, nil
}
func (m *Manager) hotspotFirewallReady(ctx context.Context, device, address, id string) (bool, error) {
	rules, err := hotspotRules(device, address, id)
	if err != nil {
		return false, err
	}
	if _, err := m.Run(ctx, "iptables", "-w", "2", "-S", "DOCKER-USER"); err != nil {
		return true, nil
	}
	for _, rule := range rules {
		if _, err := m.Run(ctx, "iptables", append([]string{"-w", "2", "-C", "DOCKER-USER"}, rule...)...); err != nil {
			return false, nil
		}
	}
	return true, nil
}
func (m *Manager) hotspotForwarding(ctx context.Context, device, address, id string, enable bool) error {
	rules, err := hotspotRules(device, address, id)
	if err != nil {
		return err
	}
	if _, err := m.Run(ctx, "iptables", "-w", "2", "-S", "DOCKER-USER"); err != nil {
		return nil
	}
	for _, rule := range rules {
		_, existsErr := m.Run(ctx, "iptables", append([]string{"-w", "2", "-C", "DOCKER-USER"}, rule...)...)
		if enable && existsErr != nil {
			if _, err := m.Run(ctx, "iptables", append([]string{"-w", "2", "-I", "DOCKER-USER"}, rule...)...); err != nil {
				return err
			}
		}
		if !enable && existsErr == nil {
			if _, err := m.Run(ctx, "iptables", append([]string{"-w", "2", "-D", "DOCKER-USER"}, rule...)...); err != nil {
				return err
			}
		}
	}
	return nil
}

// Reinstall only missing owned rules after a host/Docker restart. Read-only
// checks do not create tasks or journal noise while sharing is healthy.
func (m *Manager) ReconcileHotspot(ctx context.Context) {
	serviceCtx := ctx
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	if ctx.Err() != nil || m.Blocked != nil && m.Blocked() {
		return
	}
	entries, err := os.ReadDir(m.path("/sys/class/net"))
	if err != nil {
		return
	}
	wireless := false
	for _, entry := range entries {
		if m.wireless(entry.Name()) {
			wireless = true
			break
		}
	}
	if !wireless {
		return
	}
	profiles, err := m.wifiProfiles(ctx)
	if err != nil {
		return
	}
	for _, profile := range profiles {
		if !profile.Owned || profile.Mode != "ap" || profile.Device == "" {
			continue
		}
		address, err := m.nmField(ctx, "ipv4.addresses", profile.UUID)
		if err != nil {
			continue
		}
		if ready, err := m.hotspotFirewallReady(ctx, profile.Device, address, profile.UUID); err != nil || ready {
			continue
		}
		_, err = m.Tasks.StartWhen(serviceCtx, "network-hotspot-firewall", func() (bool, error) { return m.Blocked == nil || !m.Blocked(), nil }, func(ctx context.Context, p *tasks.Progress) error {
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
			m.priorityFailure(err)
		}
		return
	}
}

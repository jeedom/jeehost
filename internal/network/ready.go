package network

import (
	"context"
	"net/netip"
	"strings"
	"time"
)

// NM can activate IPv6 before DHCP completes. Confirmation requires the actual
// candidate and a usable IPv4, not a successful command or an address of the old profile.
func (m *Manager) waitConnection(ctx context.Context, p *Pending) (string, error) {
	timeout := m.ConnectionReadyTimeout
	if timeout == 0 {
		timeout = 30 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for {
		v, err := m.nmProperties(ctx, "GENERAL.STATE,GENERAL.CONNECTION,IP4.ADDRESS", "device", "show", p.Interface)
		if err == nil {
			// Do not accept a prefix such as 1000 or a different active profile.
			state := strings.Fields(v["GENERAL.STATE"])
			if len(state) > 0 && state[0] == "100" && v["GENERAL.CONNECTION"] == p.Candidate {
				for _, value := range strings.Fields(v["IP4.ADDRESS"]) {
					prefix, e := netip.ParsePrefix(value)
					if e == nil && prefix.Addr().Is4() && usable(prefix.Addr()) && (p.ExpectedIP == "" || prefix.Addr().String() == p.ExpectedIP) {
						return prefix.Addr().String(), nil
					}
				}
			}
		}
		select {
		case <-ctx.Done():
			return "", &applicationError{message: "connexion non prête : aucune adresse IPv4 confirmée sur le nouveau profil ; vérifiez le Wi-Fi ou le serveur DHCP"}
		case <-ticker.C:
		}
	}
}

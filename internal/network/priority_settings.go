package network

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
)

type uplinkPriorities struct {
	IPv4Metric, IPv6Metric int64
	IPv4DNS, IPv6DNS       int64
}

func (p uplinkPriorities) matches(metric int) bool {
	v := int64(metric)
	return p.IPv4Metric == v && p.IPv6Metric == v && p.IPv4DNS == v && p.IPv6DNS == v
}

// nmcli connection show reads the saved profile, not device modify's runtime
// overrides. GetAppliedConnection returns the effective settings without secrets.
// busctl is supplied by systemd on the supported Debian hosts. Do not persist or
// log its response, and never consider an unreadable value already applied.
func (m *Manager) appliedPriorities(ctx context.Context, devicePath, uuid string) (uplinkPriorities, error) {
	p := uplinkPriorities{IPv4Metric: -1, IPv6Metric: -1}
	invalid := errors.New("lecture des priorités NetworkManager appliquées indisponible")
	const prefix = "/org/freedesktop/NetworkManager/Devices/"
	if !strings.HasPrefix(devicePath, prefix) {
		return p, invalid
	}
	if _, err := strconv.ParseUint(strings.TrimPrefix(devicePath, prefix), 10, 64); err != nil {
		return p, invalid
	}
	raw, err := m.Run(ctx, "busctl", "--system", "--json=short", "--timeout=5", "--auto-start=no", "--allow-interactive-authorization=no", "call", "org.freedesktop.NetworkManager", devicePath, "org.freedesktop.NetworkManager.Device", "GetAppliedConnection", "u", "0")
	if err != nil {
		return p, invalid
	}
	var reply struct {
		Type string
		Data []json.RawMessage
	}
	if json.Unmarshal([]byte(raw), &reply) != nil || reply.Type != "a{sa{sv}}t" || len(reply.Data) != 2 {
		return p, invalid
	}
	var settings map[string]map[string]struct {
		Type string
		Data json.RawMessage
	}
	var version uint64
	if json.Unmarshal(reply.Data[0], &settings) != nil || json.Unmarshal(reply.Data[1], &version) != nil {
		return p, invalid
	}
	identity := settings["connection"]["uuid"]
	var appliedUUID string
	if identity.Type != "s" || json.Unmarshal(identity.Data, &appliedUUID) != nil || appliedUUID != uuid {
		return p, invalid
	}
	for _, field := range []struct {
		family, name, signature string
		value                   *int64
	}{
		{"ipv4", "route-metric", "x", &p.IPv4Metric},
		{"ipv6", "route-metric", "x", &p.IPv6Metric},
		{"ipv4", "dns-priority", "i", &p.IPv4DNS},
		{"ipv6", "dns-priority", "i", &p.IPv6DNS},
	} {
		value, present := settings[field.family][field.name]
		if !present {
			continue // Omitted NM defaults (-1 / 0) still need explicit priorities.
		}
		if value.Type != field.signature || string(value.Data) == "null" || json.Unmarshal(value.Data, field.value) != nil {
			return p, invalid
		}
	}
	return p, nil
}

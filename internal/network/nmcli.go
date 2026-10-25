package network

import (
	"context"
	"errors"
	"strings"
)

func (m *Manager) nm(ctx context.Context, args ...string) (string, error) {
	wait := "15"
	if len(args) >= 2 && args[0] == "connection" && args[1] == "up" {
		wait = "90"
	}
	return m.Run(ctx, "nmcli", append([]string{"--wait", wait, "--terse", "--escape", "no"}, args...)...)
}
func (m *Manager) nmField(ctx context.Context, field, uuid string) (string, error) {
	return m.nm(ctx, "--get-values", field, "connection", "show", "uuid", uuid)
}

// Named multiline properties preserve empty fields, colons in SSIDs/IPv6 and
// indexed addresses. Group related reads into one process without caching NM.
func (m *Manager) nmProperties(ctx context.Context, fields string, args ...string) (map[string]string, error) {
	output, err := m.nm(ctx, append([]string{"--mode", "multiline", "--fields", fields}, args...)...)
	if err != nil {
		return nil, err
	}
	values := make(map[string]string)
	for _, line := range strings.Split(output, "\n") {
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		key, _, indexed := strings.Cut(key, "[")
		if indexed {
			values[key] += strings.TrimSpace(value) + "\n"
		} else {
			// Terse multiline output is not padded. Spaces can belong to an SSID.
			values[key] = strings.TrimSuffix(value, "\r")
		}
	}
	return values, nil
}

func (m *Manager) nmProfile(ctx context.Context, uuid, fields string) (map[string]string, error) {
	values, err := m.nmProperties(ctx, fields, "connection", "show", "uuid", uuid)
	if err != nil {
		return nil, err
	}
	// Missing fields are not empty settings: an incomplete read must never
	// approve a profile whose custom routing or Wi-Fi mode is unknown.
	for _, field := range strings.Split(fields, ",") {
		if _, ok := values[field]; !ok {
			return nil, errors.New("lecture du profil NetworkManager incomplète")
		}
	}
	return values, nil
}

func (m *Manager) nmDevice(ctx context.Context, name string) (map[string]string, error) {
	return m.nmProperties(ctx, "GENERAL.STATE,GENERAL.CON-UUID,GENERAL.CON-PATH,GENERAL.DBUS-PATH,IP4.DNS,IP6.DNS,IP4.GATEWAY,GENERAL.TYPE,IP4.ADDRESS,IP6.ADDRESS", "device", "show", name)
}

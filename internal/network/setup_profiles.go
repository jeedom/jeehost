package network

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// Device state only says who manages the interface, not whether its connection
// will survive reboot. In particular, external profiles and /run keyfiles do not.
func (m *Manager) setupPersistentProfiles(ctx context.Context) (map[string]string, error) {
	out, err := m.nm(ctx, "--get-values", "UUID,TYPE,FILENAME", "connection", "show")
	if err != nil {
		return nil, errors.New("profils NetworkManager persistants indéterminés ; migration suspendue")
	}
	profiles := map[string]string{}
	for _, line := range strings.Split(out, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		fields := strings.SplitN(line, ":", 3)
		if len(fields) != 3 || !uuidPattern.MatchString(fields[0]) {
			return nil, errors.New("inventaire des profils NetworkManager invalide ; migration suspendue")
		}
		kind := fields[1]
		if kind != "ethernet" && kind != "802-3-ethernet" && kind != "wifi" && kind != "802-11-wireless" {
			continue
		}
		path := fields[2]
		if filepath.Clean(path) != path || (!strings.HasPrefix(path, "/etc/NetworkManager/system-connections/") && !strings.HasPrefix(path, "/usr/lib/NetworkManager/system-connections/")) {
			continue
		}
		info, err := os.Stat(m.path(path))
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		profiles[fields[0]] = kind
		if len(profiles) > 128 {
			return nil, errors.New("trop de profils NetworkManager pour une migration automatique")
		}
	}
	return profiles, nil
}

func (m *Manager) setupHasPersistentProfile(ctx context.Context, name, activeID string, profiles map[string]string) (bool, error) {
	if uuidPattern.MatchString(activeID) {
		return profiles[activeID] != "", nil
	}
	// Ask NM for compatible profiles instead of guessing from a device's name,
	// MAC address or an inactive profile whose interface-name may be empty.
	out, err := m.nm(ctx, "--get-values", "CONNECTIONS.AVAILABLE-CONNECTIONS", "device", "show", name)
	if err != nil {
		return false, errors.New("profils disponibles de l’interface indéterminés ; migration suspendue")
	}
	for _, line := range strings.Split(out, "\n") {
		id, _, _ := strings.Cut(line, "|")
		if profiles[strings.TrimSpace(id)] != "" {
			return true, nil
		}
	}
	// Without carrier, NM may not advertise an existing wired profile. Preserve
	// it and refuse an ambiguous DHCP replacement until the interface is active.
	if !m.wireless(name) {
		for _, kind := range profiles {
			if kind == "ethernet" || kind == "802-3-ethernet" {
				return false, errors.New("profil Ethernet persistant inactif non rattachable ; activez la connexion avant la migration")
			}
		}
	}
	return false, nil
}

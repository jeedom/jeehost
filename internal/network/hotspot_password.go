package network

import (
	"context"
	"errors"

	"github.com/jeedom/jeehost/internal/lock"
)

// HotspotPassword is an explicit private read, never part of an observation or
// a task result. The caller supplies the profile revision shown in its UI.
func (m *Manager) HotspotPassword(ctx context.Context, profile string) (string, error) {
	if !uuidPattern.MatchString(profile) {
		return "", errors.New("profil hotspot invalide ; actualisez le réseau")
	}
	l, err := lock.AcquireRead(m.Tasks.LockPath)
	if err != nil {
		return "", errors.New("une opération est en cours ; réessayez après sa fin")
	}
	defer l.Close()
	profiles, err := m.wifiProfiles(ctx)
	if err != nil {
		return "", err
	}
	for _, p := range profiles {
		if p.UUID == profile && p.Mode == "ap" && p.Owned && (p.Auto || p.Device != "") {
			return m.hotspotProfilePassword(ctx, p)
		}
	}
	return "", errors.New("le hotspot a changé ou est désactivé ; actualisez le réseau")
}

// NetworkManager retains the key in its existing root-only keyfile. Do not
// duplicate it in Jeehost state or include it in command arguments or errors.
func (m *Manager) hotspotProfilePassword(ctx context.Context, p wifiProfile) (string, error) {
	if !p.Owned || p.Mode != "ap" || !uuidPattern.MatchString(p.UUID) {
		return "", errors.New("mot de passe réservé au hotspot géré par Jeehost")
	}
	password, err := m.nm(ctx, "--show-secrets", "--get-values", "802-11-wireless-security.psk", "connection", "show", "uuid", p.UUID)
	if err != nil || password == "" {
		return "", errors.New("lecture du mot de passe enregistré impossible")
	}
	// Validate the returned value without quoting raw output in any error.
	r := Request{Interface: p.Interface, Action: "hotspot", SSID: p.SSID, Security: p.Security, Password: password}
	if err := r.Validate(); err != nil {
		return "", errors.New("mot de passe enregistré invalide ; renseignez une nouvelle clé")
	}
	return password, nil
}

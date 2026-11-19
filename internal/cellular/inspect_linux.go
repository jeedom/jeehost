package cellular

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/jeedom/jeego/internal/atomicfile"
)

func (m *Manager) load() (*state, error) {
	var s state
	err := atomicfile.ReadJSON(m.statePath(), &s)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil || !uuidPattern.MatchString(s.UUID) || s.Device == "" || s.Request.Validate() != nil {
		return nil, errors.New("configuration 4G invalide ; aucune modification effectuée")
	}
	return &s, nil
}
func (m *Manager) save(s *state) error { return atomicfile.WriteJSON(m.statePath(), s) }

// mmcli JSON is nested on supported distributions; flattening also accepts its
// dotted key form without depending on localized human-readable output.
func flatten(prefix string, v any, out map[string]string) {
	switch x := v.(type) {
	case map[string]any:
		for k, v := range x {
			name := k
			if prefix != "" {
				name = prefix + "." + k
			}
			flatten(name, v, out)
		}
	case string:
		out[prefix] = x
	case float64:
		out[prefix] = strconv.FormatFloat(x, 'f', -1, 64)
	}
}
func mmValues(raw string) (map[string]string, error) {
	var v any
	if err := json.Unmarshal([]byte(raw), &v); err != nil {
		return nil, errors.New("réponse ModemManager invalide")
	}
	out := map[string]string{}
	flatten("", v, out)
	return out, nil
}
func (m *Manager) modems(ctx context.Context) ([]Modem, error) {
	raw, err := m.Run(ctx, "mmcli", "--list-modems", "--output-json")
	if err != nil {
		return nil, errors.New("ModemManager inaccessible ; vérifiez son service")
	}
	var listing struct {
		Modems []string `json:"modem-list"`
	}
	if json.Unmarshal([]byte(raw), &listing) != nil || len(listing.Modems) > 16 {
		return nil, errors.New("liste des modems invalide")
	}
	result := []Modem{}
	for _, path := range listing.Modems {
		if !pathPattern.MatchString(path) {
			return nil, errors.New("identité de modem invalide")
		}
		v, err := m.modem(ctx, path)
		if err != nil {
			return nil, err
		}
		result = append(result, v)
	}
	return result, nil
}
func (m *Manager) modem(ctx context.Context, path string) (Modem, error) {
	raw, err := m.Run(ctx, "mmcli", "--modem", path, "--output-json")
	if err != nil {
		return Modem{}, errors.New("lecture du modem impossible")
	}
	v, err := mmValues(raw)
	if err != nil {
		return Modem{}, err
	}
	get := func(key string) string {
		s := v[key]
		if s == "--" || s == "unknown" {
			return ""
		}
		return s
	}
	d := Modem{Path: path, Identifier: get("modem.generic.device-identifier"), Manufacturer: get("modem.generic.manufacturer"), Model: get("modem.generic.model"), State: get("modem.generic.state"), Operator: get("modem.3gpp.operator-name")}
	// "--" et "unknown" signifient un état SIM pas encore connu, jamais un
	// verrouillage PUK : ils restent vides après suppression des espaces.
	if unlock := strings.TrimSpace(v["modem.generic.unlock-required"]); unlock != "--" && unlock != "unknown" {
		d.Unlock = unlock
	}
	if n, err := strconv.Atoi(v["modem.generic.signal-quality.value"]); err == nil && n >= 0 && n <= 100 {
		d.Signal = &n
	}
	sim := get("modem.generic.sim")
	if strings.HasPrefix(sim, "/org/freedesktop/ModemManager1/SIM/") {
		id := strings.TrimPrefix(sim, "/org/freedesktop/ModemManager1/SIM/")
		if _, err := strconv.ParseUint(id, 10, 32); err == nil {
			if raw, err := m.Run(ctx, "mmcli", "--sim", sim, "--output-json"); err == nil {
				if values, err := mmValues(raw); err == nil {
					d.SIM = values["sim.properties.iccid"]
				}
			}
		}
	}
	if d.SIM == "--" || d.SIM == "unknown" || len(d.SIM) > 64 || strings.ContainsAny(d.SIM, "\x00\n\r") {
		d.SIM = ""
	}
	return d, nil
}
func (m *Manager) Refresh(ctx context.Context) Report {
	r := Report{Modems: []Modem{}, Phase: "uninstalled", CheckedAt: m.Now().UTC()}
	r.LunaPower = m.IsLuna != nil && m.IsLuna()
	s, err := m.load()
	if err != nil {
		r.Phase = "error"
		r.Reason = err.Error()
	} else if s != nil {
		r.Settings = &Settings{Enabled: s.Enabled, Primary: s.Request.Primary, APN: s.Request.APN, Username: s.Request.Username, HasPIN: s.Request.PIN != "", HasPassword: s.Request.Password != ""}
		r.Phase = "disabled"
		if s.Enabled {
			r.Phase = "standby"
		}
		if s.PINPending {
			r.Phase = "locked"
			r.Reason = "Une tentative de déverrouillage a échoué ou a été interrompue ; vérifiez le PIN puis enregistrez de nouveau."
		}
	}
	_, nmErr := m.Run(ctx, "systemctl", "is-active", "--quiet", "NetworkManager.service")
	r.Available = nmErr == nil
	if !r.Available {
		r.Reason = "NetworkManager actif est requis ; le gestionnaire réseau actuel est conservé."
	}
	_, mmErr := m.Run(ctx, "mmcli", "--version")
	r.Installed = mmErr == nil
	if !r.Installed {
		if r.Available {
			r.Reason = "La prise en charge 4G n’est pas installée."
		}
	} else if r.Available && err == nil {
		if s == nil {
			r.Phase = "unconfigured"
		}
		r.Modems, err = m.modems(ctx)
		if s != nil {
			for _, d := range r.Modems {
				if d.Identifier == s.Device {
					r.Settings.Modem = d.Path
				}
			}
		}
		if err != nil {
			r.Phase = "error"
			r.Reason = err.Error()
		}
		if err == nil && len(r.Modems) == 0 {
			r.Reason = "Aucun modem reconnu par ModemManager."
			if s != nil && s.Enabled {
				r.Phase = "error"
			}
		}
		if s != nil && s.Enabled && !s.PINPending && r.Reason == "" {
			device, deviceErr := m.device(ctx, s)
			switch {
			case deviceErr != nil:
				r.Phase, r.Reason = "error", "État de la connexion 4G indisponible."
			case device == "" || s.NeedsApply:
				r.Phase, r.Reason = "connecting", "Connexion du modem en attente ; Jeego réessaie automatiquement."
			case s.Fallback:
				r.Phase = "fallback"
			}
		}
	}
	m.mu.Lock()
	// A manual refresh must not erase the monitor's last diagnostic.
	if s != nil && s.Enabled && r.Reason == "" && m.lastNoteReason != "" {
		r.Phase, r.Reason = m.lastNotePhase, m.lastNoteReason
	}
	m.report = r
	m.mu.Unlock()
	return r
}
func (m *Manager) primary(ctx context.Context, name string) ([]string, error) {
	if !nicPattern.MatchString(name) {
		return nil, errors.New("interface principale invalide")
	}
	raw, err := m.nm(ctx, "--fields", "GENERAL.STATE,GENERAL.TYPE,GENERAL.CON-UUID,IP4.DNS", "--mode", "multiline", "device", "show", name)
	if err != nil {
		return nil, errors.New("interface principale indisponible dans NetworkManager")
	}
	values := map[string]string{}
	dns := []string{}
	for _, line := range strings.Split(raw, "\n") {
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		v = strings.TrimSpace(v)
		values[k] = v
		if strings.HasPrefix(k, "IP4.DNS[") {
			dns = append(dns, v)
		}
	}
	if values["GENERAL.TYPE"] != "ethernet" && values["GENERAL.TYPE"] != "wifi" {
		return nil, errors.New("sélectionnez une interface Ethernet ou Wi-Fi gérée par NetworkManager")
	}
	if strings.HasPrefix(values["GENERAL.STATE"], "10 ") || values["GENERAL.STATE"] == "10" {
		return nil, errors.New("interface principale non gérée par NetworkManager")
	}
	filter := 0
	for _, name := range []string{"all", name} {
		b, err := os.ReadFile(m.path("/proc/sys/net/ipv4/conf/" + name + "/rp_filter"))
		if err != nil {
			return nil, errors.New("contrôle du filtrage réseau indisponible")
		}
		n, _ := strconv.Atoi(strings.TrimSpace(string(b)))
		if n > filter {
			filter = n
		}
	}
	if filter == 1 {
		return nil, errors.New("le filtrage IPv4 strict (rp_filter=1) empêche les tests de retour ; configurez rp_filter=2 pour all ou l’interface principale")
	}
	// The backup uses metric 1 in fallback. Never silently compete with custom
	// priority-zero routes or policy routing supplied by another application.
	for _, family := range []string{"-4", "-6"} {
		routes, err := m.Run(ctx, "ip", "-j", family, "route", "show", "default", "dev", name)
		if err != nil {
			return nil, errors.New("lecture des routes principales impossible")
		}
		var entries []struct {
			Metric int `json:"metric"`
		}
		if json.Unmarshal([]byte(routes), &entries) != nil {
			return nil, errors.New("routes principales invalides")
		}
		for _, entry := range entries {
			if entry.Metric <= 1 || entry.Metric >= 60000 {
				return nil, errors.New("priorité de route principale personnalisée incompatible avec le secours 4G")
			}
		}
	}
	return dns, nil
}
func findModem(modems []Modem, path, identifier string) (Modem, error) {
	for _, d := range modems {
		if (identifier != "" && d.Identifier == identifier) || (identifier == "" && d.Path == path) {
			if d.Identifier == "" || len(d.Identifier) > 256 || strings.ContainsAny(d.Identifier, "\x00\n\r") {
				return Modem{}, errors.New("identité persistante du modem indisponible ou invalide")
			}
			count := 0
			for _, candidate := range modems {
				if candidate.Identifier == d.Identifier {
					count++
				}
			}
			if count != 1 {
				return Modem{}, errors.New("plusieurs modems ont la même identité ; sélection automatique refusée")
			}
			return d, nil
		}
	}
	return Modem{}, fmt.Errorf("modem configuré absent ; les autres modems restent inchangés")
}

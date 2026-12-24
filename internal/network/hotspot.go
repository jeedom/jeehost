package network

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/jeedom/jeehost/internal/atomicfile"
	"github.com/jeedom/jeehost/internal/tasks"
)

type HotspotDevice struct {
	Name      string `json:"name"`
	Supported bool   `json:"supported"`
}
type HotspotReport struct {
	Error             string               `json:"error,omitempty"`
	WPA3Available     bool                 `json:"wpa3_available"`
	WPA3Reason        string               `json:"wpa3_reason,omitempty"`
	Clients           []HotspotClient      `json:"clients"`
	ClientsKnown      bool                 `json:"clients_known"`
	ClientsError      string               `json:"clients_error,omitempty"`
	Reservations      []HotspotReservation `json:"reservations"`
	ReservationsError string               `json:"reservations_error,omitempty"`
	Devices           []HotspotDevice      `json:"devices"`
	Installed         bool                 `json:"installed"`
	Missing           []string             `json:"missing,omitempty"`
	ClientConfigured  bool                 `json:"client_configured"`
	Enabled           bool                 `json:"enabled"`
	Active            bool                 `json:"active"`
	Interface         string               `json:"interface,omitempty"`
	Profile           string               `json:"profile,omitempty"`
	SSID              string               `json:"ssid,omitempty"`
	Address           string               `json:"address,omitempty"`
	Security          string               `json:"security,omitempty"`
	Reason            string               `json:"reason,omitempty"`
}
type wifiProfile struct {
	UUID, Device, File, Mode string
	Interface, Address       string
	Auto                     bool
	Owned                    bool
	SSID                     string
	Security                 string
}

func hotspotEnabled(profiles []wifiProfile) bool {
	for _, p := range profiles {
		if p.Mode == "ap" && (p.Auto || p.Device != "") {
			return true
		}
	}
	return false
}

type profileReader func(context.Context) ([]wifiProfile, error)

// cycleWifiProfiles partage un inventaire réussi entre les contrôles d'un même
// cycle du moniteur. Une erreur n'est pas mémorisée et le lecteur est recréé à
// chaque cycle : aucun profil n'est conservé entre deux relevés.
func (m *Manager) cycleWifiProfiles() profileReader {
	var profiles []wifiProfile
	read := false
	return func(ctx context.Context) ([]wifiProfile, error) {
		if read {
			return append([]wifiProfile(nil), profiles...), nil
		}
		result, err := m.wifiProfiles(ctx)
		if err != nil {
			return nil, err
		}
		profiles, read = result, true
		return append([]wifiProfile(nil), profiles...), nil
	}
}

func (m *Manager) hasWirelessInterface() (bool, error) {
	entries, err := os.ReadDir(m.path("/sys/class/net"))
	if err != nil {
		return false, err
	}
	for _, entry := range entries {
		if m.wireless(entry.Name()) {
			return true, nil
		}
	}
	return false, nil
}

// Include inactive, autoconnecting profiles: disconnecting a client for the
// current boot alone is insufficient to prevent client/AP competition later.
func (m *Manager) wifiProfiles(ctx context.Context) ([]wifiProfile, error) {
	raw, err := m.nm(ctx, "--get-values", "UUID,TYPE,AUTOCONNECT,DEVICE,FILENAME", "connection", "show")
	if err != nil {
		return nil, errors.New("profils Wi-Fi indéterminés")
	}
	result := []wifiProfile{}
	for _, line := range strings.Split(raw, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		f := strings.SplitN(line, ":", 5)
		if len(f) != 5 || !uuidPattern.MatchString(f[0]) {
			return nil, errors.New("inventaire des profils Wi-Fi invalide")
		}
		if f[1] != "wifi" && f[1] != "802-11-wireless" {
			continue
		}
		if f[2] != "yes" && f[2] != "no" {
			return nil, errors.New("activation Wi-Fi indéterminée")
		}
		device := f[3]
		if device == "--" {
			device = ""
		}
		if device != "" && !interfacePattern.MatchString(device) {
			return nil, errors.New("interface Wi-Fi indéterminée")
		}
		p := wifiProfile{UUID: f[0], Device: device, File: f[4], Auto: f[2] == "yes"}
		// Un profil client ouvert n'a pas de réglage 802-11-wireless-security :
		// nmcli n'imprime alors aucune ligne pour key-mgmt. Ce champ n'est donc
		// demandé qu'aux profils AP, pour lesquels son absence reste un refus.
		values, err := m.nmProfile(ctx, p.UUID, "802-11-wireless.mode,connection.id,802-11-wireless.ssid,connection.interface-name,ipv4.addresses")
		if err != nil {
			return nil, err
		}
		p.Mode = values["802-11-wireless.mode"]
		p.Interface, p.Address = values["connection.interface-name"], values["ipv4.addresses"]
		if p.Mode == "ap" {
			security, err := m.nmProfile(ctx, p.UUID, "802-11-wireless.mode,802-11-wireless-security.key-mgmt")
			if err != nil {
				return nil, err
			}
			if security["802-11-wireless.mode"] != "ap" {
				return nil, errors.New("mode du profil Wi-Fi modifié pendant la lecture")
			}
			p.Owned = values["connection.id"] == "jeehost-"+p.UUID && p.File == "/etc/NetworkManager/system-connections/jeehost-"+p.UUID+".nmconnection"
			p.SSID = values["802-11-wireless.ssid"]
			p.Security = security["802-11-wireless-security.key-mgmt"]
		}
		result = append(result, p)
		if len(result) > 128 {
			return nil, errors.New("trop de profils Wi-Fi")
		}
	}
	return result, nil
}
func (m *Manager) hotspotSupported(ctx context.Context, name string) bool {
	if !m.supportedInterface(name) || !m.wireless(name) {
		return false
	}
	values, err := m.nmProperties(ctx, "GENERAL.STATE,WIFI-PROPERTIES.AP,WIFI-PROPERTIES.WPA2", "device", "show", name)
	if err != nil {
		return false
	}
	state := strings.Fields(values["GENERAL.STATE"])
	return len(state) > 0 && state[0] != "10" && values["WIFI-PROPERTIES.AP"] == "yes" && values["WIFI-PROPERTIES.WPA2"] == "yes"
}

func (m *Manager) HotspotStatus(ctx context.Context, interfaces []Interface) *HotspotReport {
	r := &HotspotReport{Devices: []HotspotDevice{}}
	for _, i := range interfaces {
		if i.Wireless {
			r.Devices = append(r.Devices, HotspotDevice{i.Name, m.hotspotSupported(ctx, i.Name)})
		}
	}
	if len(r.Devices) == 0 {
		return nil
	}
	r.WPA3Available, r.WPA3Reason = m.hotspotWPA3(ctx)
	for _, p := range []struct {
		name, command string
		args          []string
	}{{"dnsmasq-base", "dnsmasq", []string{"--version"}}, {"nftables", "nft", []string{"--version"}}, {"iw", "iw", []string{"--version"}}} {
		if _, err := m.Run(ctx, p.command, p.args...); err != nil {
			r.Missing = append(r.Missing, p.name)
		}
	}
	r.Installed = len(r.Missing) == 0
	profiles, err := m.wifiProfiles(ctx)
	if err != nil {
		r.Reason = err.Error()
		return r
	}
	for _, p := range profiles {
		if p.Mode != "ap" && (p.Auto || p.Device != "") {
			r.ClientConfigured = true
		}
		if p.Mode == "ap" && (p.Auto || p.Device != "") {
			if !p.Owned {
				r.Reason = "Un point d’accès géré hors de Jeehost est configuré."
				continue
			}
			r.Enabled = true
			r.Profile = p.UUID
			for _, i := range interfaces {
				if i.Name == p.Device && i.Profile == p.UUID && i.Connected && i.Hotspot {
					r.Active = true
				}
			}
			r.Interface = p.Device
			r.SSID = p.SSID
			r.Address = strings.Split(p.Address, "/")[0]
			r.Security = p.Security
			if r.Interface == "" {
				r.Interface = p.Interface
			}
		}
	}
	if r.ClientConfigured && r.Reason == "" {
		r.Reason = "Désactivez d’abord les connexions Wi-Fi client avant d’utiliser le hotspot."
	}
	r.Error = m.hotspotDiagnosticMessage()
	if r.Enabled {
		config, err := m.readHotspotDHCP()
		if err != nil {
			r.ReservationsError = err.Error()
		} else if config.matches(r.Interface, r.Address+"/24") && config.Active {
			r.Reservations = config.Entries
		}
	}
	if r.Active {
		clients, err := m.hotspotClients(ctx, r.Interface, r.Address+"/24")
		if err != nil {
			r.ClientsError = err.Error()
		} else {
			r.Clients, r.ClientsKnown = clients, true
		}
	}
	return r
}

func (m *Manager) InstallHotspotWork() tasks.Work {
	return func(ctx context.Context, p *tasks.Progress) error {
		if m.Blocked != nil && m.Blocked() {
			return errors.New("opération réseau ou mise à jour en cours")
		}
		if m.BeforeChange != nil {
			if err := m.BeforeChange(ctx); err != nil {
				return err
			}
		}
		entries, err := os.ReadDir(m.path("/sys/class/net"))
		if err != nil {
			return err
		}
		supported := false
		for _, entry := range entries {
			if m.hotspotSupported(ctx, entry.Name()) {
				supported = true
				break
			}
		}
		if !supported {
			return errors.New("aucune interface Wi-Fi ne prend en charge un hotspot WPA2")
		}
		return m.Provision.EnsureHotspot(ctx, p.Step)
	}
}

func (m *Manager) prepareWifiMode(ctx context.Context, i Interface, r Request, p *Pending) (*Pending, func(context.Context) error, error) {
	profiles, err := m.wifiProfiles(ctx)
	if err != nil {
		return nil, nil, err
	}
	if r.Action == "hotspot" {
		if r.Security == "sae" {
			if available, reason := m.hotspotWPA3(ctx); !available {
				return nil, nil, errors.New(reason)
			}
		}
		var previous *wifiProfile
		p.Candidate = "jeehost-" + p.ID
		if !m.hotspotSupported(ctx, r.Interface) {
			return nil, nil, errors.New("le système ou son pilote Wi-Fi ne prend pas en charge un hotspot WPA2")
		}
		for _, profile := range profiles {
			if profile.Mode != "ap" && (profile.Auto || profile.Device != "") {
				return nil, nil, errors.New("désactivez d’abord les connexions Wi-Fi client avant d’utiliser le hotspot")
			}
			if profile.Mode == "ap" && (profile.Auto || profile.Device != "") {
				if !profile.Owned || profile.Interface != i.Name || previous != nil {
					return nil, nil, errors.New("un autre hotspot est déjà configuré ; modification refusée")
				}
				copy := profile
				previous = &copy
			}
		}
		if r.Reservations != nil && (previous == nil || r.Reservations.Profile != previous.UUID) {
			return nil, nil, errors.New("le profil du hotspot a changé ; actualisez le réseau avant de modifier les réservations DHCP")
		}
		if r.Password == "" {
			if previous == nil {
				return nil, nil, errors.New("renseignez un mot de passe pour le nouveau hotspot")
			}
			r.Password, err = m.hotspotProfilePassword(ctx, *previous)
			if err != nil {
				return nil, nil, err
			}
			if err := r.Validate(); err != nil {
				return nil, nil, errors.New("la clé enregistrée ne convient pas à cette sécurité ; renseignez une nouvelle clé")
			}
		}
		for _, cmd := range []string{"dnsmasq", "nft"} {
			if _, err := m.Run(ctx, cmd, "--version"); err != nil {
				return nil, nil, errors.New("installez la prise en charge du hotspot depuis Réseau")
			}
		}
		radio, err := m.nm(ctx, "radio", "wifi")
		if err != nil || radio != "enabled" {
			return nil, nil, errors.New("activez la radio Wi-Fi de l’hôte avant le hotspot")
		}
		address := ""
		if previous != nil {
			address = previous.Address
			if _, err := hotspotRules(i.Name, address, previous.UUID); err != nil {
				return nil, nil, err
			}
			p.WifiProfiles = []WifiProfileUndo{{UUID: previous.UUID, Autoconnect: previous.Auto, Device: previous.Device, HotspotInterface: i.Name, HotspotNetwork: address}}
		} else {
			// Choose a subnet absent from every current host/container route.
			raw, err := m.Run(ctx, "ip", "-j", "-4", "route", "show", "table", "all")
			if err != nil {
				return nil, nil, err
			}
			address, err = hotspotAddress(raw)
			if err != nil {
				return nil, nil, err
			}
			p.NoConfirmation = true
		}
		p.OldProfile = ""
		p.NewFile = "/etc/NetworkManager/system-connections/" + p.Candidate + ".nmconnection"
		p.ExpectedIP = strings.Split(address, "/")[0]
		p.HotspotDHCP, err = m.prepareHotspotDHCP(i.Name, address, r.Reservations)
		if err != nil {
			return nil, nil, err
		}
		if _, err := os.Lstat(m.path(p.NewFile)); !errors.Is(err, os.ErrNotExist) {
			return nil, nil, errors.New("profil hotspot cible déjà présent ou inaccessible")
		}
		contents := hotspotKeyfile(r, p, address)
		p.HotspotRadio, err = m.prepareHotspotRadio(ctx, i.Name, p.ID)
		if err != nil {
			return nil, nil, err
		}
		return p, func(ctx context.Context) error {
			if err := atomicfile.Write(m.path(p.NewFile), []byte(contents), 0600); err != nil {
				return errors.New("écriture du profil hotspot impossible")
			}
			if _, err := m.nm(ctx, "connection", "load", m.path(p.NewFile)); err != nil {
				return &applicationError{"hotspot : chargement du profil NetworkManager impossible"}
			}
			if err := m.disableWifiProfiles(ctx, p.WifiProfiles); err != nil {
				return err
			}
			if err := m.changeHotspotDHCP(ctx, p.HotspotDHCP, false); err != nil {
				return &applicationError{"réservations DHCP du hotspot : " + err.Error()}
			}
			if err := m.changeHotspotRadio(ctx, p.HotspotRadio, false); err != nil {
				return &applicationError{"hotspot : mise au repos des interfaces de la radio partagée impossible"}
			}
			if _, err := m.nm(ctx, "connection", "up", "uuid", p.ID, "ifname", i.Name); err != nil {
				return &applicationError{"hotspot : activation Wi-Fi en échec ; vérifiez le pilote, la sécurité WPA choisie et les journaux NetworkManager"}
			}
			if err := m.verifyHotspot(ctx, i.Name, p.ID, address); err != nil {
				return &applicationError{"hotspot : " + err.Error()}
			}
			if err := m.hotspotForwarding(ctx, i.Name, p.ExpectedIP+"/24", p.ID, true); err != nil {
				return &applicationError{"hotspot activé par NetworkManager, mais partage Docker impossible ; vérifiez le pare-feu et les modules du noyau"}
			}
			return nil
		}, nil
	}
	p.OldProfile = ""
	p.Candidate = ""
	for _, profile := range profiles {
		if r.Action == "wifi-disable" && profile.Mode != "ap" && (profile.Auto || profile.Device != "") || r.Action == "hotspot-stop" && profile.Mode == "ap" && profile.Owned && (profile.Auto || profile.Device != "") {
			undo := WifiProfileUndo{UUID: profile.UUID, Autoconnect: profile.Auto, Device: profile.Device}
			if r.Action == "hotspot-stop" {
				undo.HotspotInterface, undo.HotspotNetwork = profile.Interface, profile.Address
				if _, err := hotspotRules(undo.HotspotInterface, undo.HotspotNetwork, profile.UUID); err != nil {
					return nil, nil, err
				}
			}
			p.WifiProfiles = append(p.WifiProfiles, undo)
		}
	}
	if len(p.WifiProfiles) == 0 {
		return nil, nil, errors.New("aucune connexion Wi-Fi correspondante à désactiver")
	}
	if r.Action == "hotspot-stop" {
		config, err := m.readHotspotDHCP()
		if err != nil {
			return nil, nil, err
		}
		for _, profile := range p.WifiProfiles {
			if config.matches(profile.HotspotInterface, profile.HotspotNetwork) && config.Active {
				inactive := *config
				inactive.Active = false
				p.HotspotDHCP = &hotspotDHCPChange{Before: config, After: &inactive}
				break
			}
		}
		p.HotspotRadio, err = m.prepareHotspotRadio(ctx, "", "")
		if err != nil {
			return nil, nil, err
		}
	}
	return p, func(ctx context.Context) error {
		if err := m.disableWifiProfiles(ctx, p.WifiProfiles); err != nil {
			return err
		}
		if err := m.changeHotspotDHCP(ctx, p.HotspotDHCP, false); err != nil {
			return &applicationError{"réservations DHCP du hotspot : " + err.Error()}
		}
		return m.changeHotspotRadio(ctx, p.HotspotRadio, false)
	}, nil
}

func (m *Manager) disableWifiProfiles(ctx context.Context, profiles []WifiProfileUndo) error {
	for _, profile := range profiles {
		if profile.HotspotInterface != "" {
			if err := m.hotspotForwarding(ctx, profile.HotspotInterface, profile.HotspotNetwork, profile.UUID, false); err != nil {
				return err
			}
		}
		if _, err := m.nm(ctx, "connection", "modify", "uuid", profile.UUID, "connection.autoconnect", "no"); err != nil {
			return err
		}
		if profile.Device != "" {
			if _, err := m.nm(ctx, "connection", "down", "uuid", profile.UUID); err != nil {
				return err
			}
		}
	}
	return nil
}

func (m *Manager) verifyHotspot(ctx context.Context, device, id, address string) error {
	timeout := m.HotspotReadyTimeout
	if timeout == 0 {
		timeout = 5 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	for {
		err := m.observeHotspot(ctx, device, id, address)
		if err == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(250 * time.Millisecond):
		}
	}
}

func (m *Manager) observeHotspot(ctx context.Context, device, id, address string) error {
	v, err := m.nmDevice(ctx, device)
	if err != nil {
		return errors.New("lecture de l'interface après activation impossible")
	}
	state := strings.Fields(v["GENERAL.STATE"])
	if len(state) == 0 {
		return errors.New("état NetworkManager absent après activation")
	}
	code, err := strconv.Atoi(state[0])
	if err != nil || code != 100 {
		return fmt.Errorf("interface hotspot non activée (état NetworkManager %d)", code)
	}
	if v["GENERAL.CON-UUID"] != id {
		return errors.New("un autre profil est actif sur l'interface du hotspot")
	}
	found := false
	for _, value := range strings.Fields(v["IP4.ADDRESS"]) {
		found = found || value == address
	}
	if !found {
		return errors.New("adresse du hotspot absente ; vérifiez le partage IPv4 dans NetworkManager")
	}
	return nil
}

func hotspotKeyfile(r Request, p *Pending, address string) string {
	data := wifiKeyfile(r, p)
	data = strings.Replace(data, "mode=infrastructure", "mode=ap\nband=bg\nchannel=6\npowersave=2", 1)
	data = strings.Replace(data, "[ipv4]\nmethod=auto", "[ipv4]\nmethod=shared\naddress1="+address, 1)
	data = strings.Replace(data, "[ipv6]\nmethod=auto", "[ipv6]\nmethod=disabled", 1)
	pmf := "1"
	if r.Security == "sae" {
		pmf = "3"
	}
	data = strings.Replace(data, "key-mgmt="+r.Security, "key-mgmt="+r.Security+"\nproto=rsn\npairwise=ccmp\ngroup=ccmp\npmf="+pmf, 1)
	return data
}

func (m *Manager) undoWifiProfiles(ctx context.Context, p *Pending) error {
	for _, profile := range p.WifiProfiles {
		current, err := m.nmField(ctx, "connection.autoconnect", profile.UUID)
		if err != nil {
			return err
		}
		// Already restored after an interrupted rollback is also valid.
		want := "no"
		if profile.Autoconnect {
			want = "yes"
		}
		if current != "no" && current != want {
			return errors.New("profil Wi-Fi modifié hors de Jeehost ; restauration suspendue")
		}
		if _, err := m.nm(ctx, "connection", "modify", "uuid", profile.UUID, "connection.autoconnect", want); err != nil {
			return err
		}
		if profile.Device != "" {
			if _, err := m.nm(ctx, "connection", "up", "uuid", profile.UUID, "ifname", profile.Device); err != nil {
				return err
			}
		}
		if profile.HotspotInterface != "" && profile.Device != "" {
			if err := m.hotspotForwarding(ctx, profile.HotspotInterface, profile.HotspotNetwork, profile.UUID, true); err != nil {
				return err
			}
		}
	}
	return nil
}

func hotspotAddress(raw string) (string, error) {
	var routes []struct {
		Destination string `json:"dst"`
	}
	if err := json.Unmarshal([]byte(raw), &routes); err != nil {
		return "", err
	}
	for n := 0; n < 256; n++ {
		prefix := netip.MustParsePrefix(fmt.Sprintf("10.42.%d.0/24", n))
		free := true
		for _, route := range routes {
			if route.Destination == "default" || route.Destination == "" {
				continue
			}
			existing, err := netip.ParsePrefix(route.Destination)
			if err != nil {
				if addr, e := netip.ParseAddr(route.Destination); e == nil {
					existing = netip.PrefixFrom(addr, 32)
				} else {
					return "", errors.New("route IPv4 indéterminée")
				}
			}
			if existing.Bits() != 0 && existing.Overlaps(prefix) {
				free = false
				break
			}
		}
		if free {
			return fmt.Sprintf("10.42.%d.1/24", n), nil
		}
	}
	return "", errors.New("aucun sous-réseau disponible pour le hotspot")
}

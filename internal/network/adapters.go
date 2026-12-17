package network

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jeedom/jeehost/internal/atomicfile"

	"github.com/jeedom/jeehost/internal/nmutil"
)

func (m *Manager) prepare(ctx context.Context, r Request) (*Pending, func(context.Context) error, error) {
	if !m.supportedInterface(r.Interface) {
		return nil, nil, errors.New("choisissez une interface réseau prise en charge sans bridge ni bond")
	}
	i := m.managed(ctx, r.Interface)
	if i.Reason != "" && r.Action != "hotspot-stop" && r.Action != "wifi-disable" && !(r.Action == "hotspot" && i.Hotspot) {
		return nil, nil, errors.New(i.Reason)
	}
	if r.Action != "" && (!i.Wireless || i.Manager != "NetworkManager") {
		return nil, nil, errors.New("interface Wi-Fi gérée par NetworkManager requise")
	}
	id, err := nmutil.NewUUID()
	if err != nil {
		return nil, nil, err
	}
	timeout := m.Timeout
	if timeout == 0 {
		timeout = ConfirmTimeout
	}
	p := &Pending{ID: id, Interface: r.Interface, Manager: i.Manager, Deadline: time.Now().UTC().Add(timeout), Phase: "applying", Action: r.Action}
	if r.Mode == "static" {
		prefix, _ := netip.ParsePrefix(r.Address)
		p.ExpectedIP = prefix.Addr().String()
	}
	if i.Manager != "NetworkManager" {
		return nil, nil, errors.New("NetworkManager est le seul gestionnaire pris en charge ; installez-le depuis Réseau")
	}
	return m.prepareNM(ctx, i, r, p)
}
func (m *Manager) prepareNM(ctx context.Context, i Interface, r Request, p *Pending) (*Pending, func(context.Context) error, error) {
	if r.Action == "hotspot" || r.Action == "hotspot-stop" || r.Action == "wifi-disable" {
		return m.prepareWifiMode(ctx, i, r, p)
	}
	if r.Action == "connect" {
		profiles, err := m.wifiProfiles(ctx)
		if err != nil {
			return nil, nil, err
		}
		for _, profile := range profiles {
			if profile.Mode == "ap" && (profile.Auto || profile.Device != "") {
				return nil, nil, errors.New("désactivez d’abord le hotspot avant de connecter le Wi-Fi client")
			}
		}
	}
	p.OldProfile = i.Profile
	p.Candidate = "jeehost-" + p.ID
	if i.Profile != "" {
		devices, err := m.nmField(ctx, "GENERAL.DEVICES", i.Profile)
		if err != nil || devices != i.Name {
			return nil, nil, errors.New("profil actif ambigu ou partagé entre interfaces ; modification refusée")
		}
	}
	if r.Action == "disconnect" {
		p.Candidate = ""
		if p.OldProfile == "" {
			return nil, nil, errors.New("interface Wi-Fi déjà déconnectée")
		}
		return p, func(ctx context.Context) error { _, err := m.nm(ctx, "device", "disconnect", i.Name); return err }, nil
	}
	if r.Action == "connect" {
		radio, err := m.nm(ctx, "radio", "wifi")
		if err != nil || radio != "enabled" {
			return nil, nil, errors.New("radio Wi-Fi désactivée ou indisponible ; activez-la sur l'hôte")
		}
		p.NewFile = "/etc/NetworkManager/system-connections/" + p.Candidate + ".nmconnection"
		if _, err = os.Lstat(m.path(p.NewFile)); !errors.Is(err, os.ErrNotExist) {
			return nil, nil, errors.New("profil cible déjà présent ou inaccessible")
		}
		contents := wifiKeyfile(r, p)
		return p, func(ctx context.Context) error {
			if err := atomicfile.Write(m.path(p.NewFile), []byte(contents), 0600); err != nil {
				return errors.New("écriture du profil Wi-Fi impossible")
			}
			if _, err := m.nm(ctx, "connection", "load", m.path(p.NewFile)); err != nil {
				return err
			}
			_, err := m.nm(ctx, "connection", "up", "uuid", p.ID, "ifname", i.Name)
			return err
		}, nil
	}
	if p.OldProfile == "" {
		if i.Wireless {
			return nil, nil, errors.New("connectez le Wi-Fi avant de modifier IPv4")
		}
		p.NewFile = "/etc/NetworkManager/system-connections/" + p.Candidate + ".nmconnection"
		if _, err := os.Lstat(m.path(p.NewFile)); !errors.Is(err, os.ErrNotExist) {
			return nil, nil, errors.New("profil cible déjà présent ou inaccessible")
		}
		profile := newImported(i.Name)
		profile.UUID = p.ID
		if r.Mode == "static" {
			profile.IPv4.Method, profile.IPv4.Gateway = "manual", r.Gateway
			profile.IPv4.Addresses = []string{r.Address}
		}
		profile.IPv4.DNS, profile.IPv4.IgnoreDNS = r.DNS, len(r.DNS) > 0
		contents := strings.Replace(string(importKeyfile(profile)), "id=jeehost-import-"+p.ID, "id="+p.Candidate, 1)
		contents = strings.Replace(contents, "[ipv4]\n", "[ipv4]\nmay-fail=false\n", 1)
		return p, func(ctx context.Context) error {
			if err := atomicfile.Write(m.path(p.NewFile), []byte(contents), 0600); err != nil {
				return err
			}
			if _, err := m.nm(ctx, "connection", "load", m.path(p.NewFile)); err != nil {
				return err
			}
			_, err := m.nm(ctx, "connection", "up", "uuid", p.ID, "ifname", i.Name)
			return err
		}, nil
	}
	// Preserve IPv6 and all unrelated settings. Custom IPv4 routes require an administrator.
	for _, field := range []string{"ipv4.routes", "ipv4.routing-rules"} {
		v, err := m.nmField(ctx, field, p.OldProfile)
		if err != nil || v != "" && v != "--" {
			return nil, nil, errors.New("routes IPv4 personnalisées ou indéterminées ; modification automatique refusée")
		}
	}
	return p, func(ctx context.Context) error {
		if _, err := m.nm(ctx, "connection", "clone", "uuid", p.OldProfile, p.Candidate); err != nil {
			return err
		}
		address, gateway, method, ignoreDNS := "", "", "auto", "no"
		if r.Mode == "static" {
			address, gateway, method = r.Address, r.Gateway, "manual"
		}
		if len(r.DNS) > 0 {
			ignoreDNS = "yes"
		}
		args := []string{"connection", "modify", "id", p.Candidate, "connection.autoconnect", "yes", "connection.autoconnect-priority", "999", "connection.interface-name", i.Name, "ipv4.addresses", address, "ipv4.gateway", gateway, "ipv4.dns", strings.Join(r.DNS, ","), "ipv4.ignore-auto-dns", ignoreDNS, "ipv4.method", method, "ipv4.may-fail", "no"}
		if _, err := m.nm(ctx, args...); err != nil {
			return err
		}
		_, err := m.nm(ctx, "connection", "up", "id", p.Candidate, "ifname", i.Name)
		return err
	}, nil
}
func wifiKeyfile(r Request, p *Pending) string {
	// NM's keyfile byte-array format handles punctuation and leading spaces in SSIDs.
	var ssid strings.Builder
	for _, b := range []byte(r.SSID) {
		fmt.Fprintf(&ssid, "%d;", b)
	}
	s := fmt.Sprintf("[connection]\nid=%s\nuuid=%s\ntype=wifi\ninterface-name=%s\nautoconnect=true\nautoconnect-priority=999\n\n[wifi]\nmode=infrastructure\nssid=%s\n", p.Candidate, p.ID, r.Interface, ssid.String())
	if r.Security != "open" {
		s += fmt.Sprintf("\n[wifi-security]\nkey-mgmt=%s\npsk=%s\n", r.Security, nmutil.KeyfileEscape(r.Password))
	}
	return s + "\n[ipv4]\nmethod=auto\nmay-fail=false\n\n[ipv6]\nmethod=auto\n"
}

// Legacy reload is retained only to recover transactions written by an older Jeehost.
func (m *Manager) reload(ctx context.Context, p *Pending) error {
	if p.Manager == "systemd-networkd" {
		if _, err := m.Run(ctx, "networkctl", "reload"); err != nil {
			return err
		}
		_, err := m.Run(ctx, "networkctl", "reconfigure", p.Interface)
		return err
	}
	// Reconfigure this interface only, including its unchanged IPv6 stanzas.
	// ifdown may lower the link, so omitting inet6 here would lose static IPv6.
	current, err := os.ReadFile(m.path(p.File))
	if err != nil {
		return err
	}
	old, newData := p.Before, current
	if digest(current) == digest(p.Before) {
		old = p.After
		newData = p.Before
	}
	oldConfig, err := m.ifupConfig(p.File, old)
	if err != nil {
		return err
	}
	newConfig, err := m.ifupConfig(p.File, newData)
	if err != nil {
		return err
	}
	runtimeFile := filepath.Join(filepath.Dir(m.Tasks.LockPath), "network-apply.interfaces")
	defer os.Remove(runtimeFile)
	if err = atomicfile.Write(runtimeFile, oldConfig, 0600); err != nil {
		return err
	}
	_, downErr := m.Run(ctx, "ifdown", "--force", "--interfaces", runtimeFile, p.Interface)

	if err = atomicfile.Write(runtimeFile, newConfig, 0600); err != nil {
		return err
	}
	_, err = m.Run(ctx, "ifup", "--force", "--interfaces", runtimeFile, p.Interface)
	return errors.Join(downErr, err)
}
func (m *Manager) undo(ctx context.Context, p *Pending) error {
	// Restore dnsmasq's configuration before restarting the preceding profile.
	if err := m.changeHotspotDHCP(ctx, p.HotspotDHCP, true); err != nil {
		return err
	}
	if p.Action == "hotspot" && p.ExpectedIP != "" {
		if err := m.hotspotForwarding(ctx, p.Interface, p.ExpectedIP+"/24", p.ID, false); err != nil {
			return err
		}
	}
	if p.Action == "wifi-disable" || p.Action == "hotspot-stop" {
		// Stop rollback must quiet sibling interfaces before restarting the AP.
		if err := m.changeHotspotRadio(ctx, p.HotspotRadio, true); err != nil {
			return err
		}
		return m.undoWifiProfiles(ctx, p)
	}
	if p.Manager == "NetworkManager" {
		names, err := m.nm(ctx, "--get-values", "NAME", "connection", "show")
		if err != nil {
			return err
		}
		candidateExists := false
		for _, name := range strings.Split(names, "\n") {
			if name == p.Candidate && p.Candidate != "" {
				candidateExists = true
			}
		}
		if candidateExists {
			if _, err = m.nm(ctx, "connection", "modify", "id", p.Candidate, "connection.autoconnect", "no"); err != nil {
				return err
			}
		}
		if p.Action == "hotspot" && len(p.WifiProfiles) > 0 {
			if err = m.undoWifiProfiles(ctx, p); err != nil {
				return err
			}
		} else if p.OldProfile != "" {
			if _, err = m.nm(ctx, "connection", "up", "uuid", p.OldProfile, "ifname", p.Interface); err != nil {
				return err
			}
		} else {
			state, e := m.nm(ctx, "--get-values", "GENERAL.STATE", "device", "show", p.Interface)
			if e != nil {
				return e
			}
			if !strings.HasPrefix(state, "30") && !strings.HasPrefix(state, "20") {
				if _, err = m.nm(ctx, "device", "disconnect", p.Interface); err != nil {
					return err
				}
			}
		}
		if candidateExists {
			if _, err = m.nm(ctx, "connection", "delete", "id", p.Candidate); err != nil {
				return err
			}
		}

		if p.NewFile != "" {
			if err := os.Remove(m.path(p.NewFile)); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
		if err := m.changeHotspotRadio(ctx, p.HotspotRadio, true); err != nil {
			return err
		}
		return nil
	}
	now, err := os.ReadFile(m.path(p.File))
	if err != nil {
		return err
	}
	if digest(now) != digest(p.Before) {
		if digest(now) != p.AfterHash {
			return errors.New("fichier réseau modifié par un tiers ; retour automatique suspendu")
		}
		if err = atomicfile.Write(m.path(p.File), p.Before, os.FileMode(p.FileMode)); err != nil {
			return err
		}
	}
	return m.reload(ctx, p)
}

// Flatten the actual included files, substituting only the selected file. Both
// address families of the named interface are restored by normal ifupdown hooks.
func (m *Manager) ifupConfig(selected string, replacement []byte) ([]byte, error) {
	files, err := m.ifupFiles()
	if err != nil {
		return nil, err
	}
	var b strings.Builder
	for _, file := range files {
		data := m.read(file)
		if file == selected {
			data = string(replacement)
		}
		for _, line := range strings.Split(data, "\n") {
			f := strings.Fields(line)
			if len(f) > 0 && (f[0] == "source" || f[0] == "source-directory") {
				continue
			}
			if len(f) > 0 && (f[0] == "mapping" || f[0] == "rename") {
				return nil, errors.New("mapping/renommage ifupdown non pris en charge")
			}
			b.WriteString(line)
			b.WriteByte('\n')
		}
	}
	return []byte(b.String()), nil
}

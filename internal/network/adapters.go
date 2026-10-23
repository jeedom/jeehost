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

	"github.com/jeedom/jeego/internal/atomicfile"
)

func (m *Manager) prepare(ctx context.Context, r Request) (*Pending, func(context.Context) error, error) {
	if !m.supportedInterface(r.Interface) {
		return nil, nil, errors.New("choisissez une interface réseau prise en charge sans bridge ni bond")
	}
	i := m.managed(ctx, r.Interface)
	if i.Reason != "" {
		return nil, nil, errors.New(i.Reason)
	}
	if r.Action != "" && (!i.Wireless || i.Manager != "NetworkManager") {
		return nil, nil, errors.New("interface Wi-Fi gérée par NetworkManager requise")
	}
	id, err := newID()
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
	switch i.Manager {
	case "NetworkManager":
		return m.prepareNM(ctx, i, r, p)
	case "systemd-networkd", "ifupdown":
		return m.prepareFile(ctx, i, r, p)
	default:
		return nil, nil, errors.New("gestionnaire réseau non pris en charge")
	}
}
func (m *Manager) prepareNM(ctx context.Context, i Interface, r Request, p *Pending) (*Pending, func(context.Context) error, error) {
	p.OldProfile = i.Profile
	p.Candidate = "jeego-" + p.ID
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
		return nil, nil, errors.New("un profil NetworkManager actif est requis pour modifier IPv4")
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
		args := []string{"connection", "modify", "id", p.Candidate, "connection.autoconnect", "yes", "connection.autoconnect-priority", "2147483647", "connection.interface-name", i.Name, "ipv4.addresses", address, "ipv4.gateway", gateway, "ipv4.dns", strings.Join(r.DNS, ","), "ipv4.ignore-auto-dns", ignoreDNS, "ipv4.method", method}
		if _, err := m.nm(ctx, args...); err != nil {
			return err
		}
		_, err := m.nm(ctx, "connection", "up", "id", p.Candidate, "ifname", i.Name)
		return err
	}, nil
}
func keyEscape(s string) string {
	s = strings.ReplaceAll(s, "\\", "\\\\")
	s = strings.ReplaceAll(s, " ", "\\s")
	return s
}
func wifiKeyfile(r Request, p *Pending) string {
	// NM's keyfile byte-array format handles punctuation and leading spaces in SSIDs.
	var ssid strings.Builder
	for _, b := range []byte(r.SSID) {
		fmt.Fprintf(&ssid, "%d;", b)
	}
	s := fmt.Sprintf("[connection]\nid=%s\nuuid=%s\ntype=wifi\ninterface-name=%s\nautoconnect=true\nautoconnect-priority=2147483647\n\n[wifi]\nmode=infrastructure\nssid=%s\n", p.Candidate, p.ID, r.Interface, ssid.String())
	if r.Security != "open" {
		s += fmt.Sprintf("\n[wifi-security]\nkey-mgmt=%s\npsk=%s\n", r.Security, keyEscape(r.Password))
	}
	return s + "\n[ipv4]\nmethod=auto\n\n[ipv6]\nmethod=auto\n"
}
func (m *Manager) prepareFile(ctx context.Context, i Interface, r Request, p *Pending) (*Pending, func(context.Context) error, error) {
	if r.Action != "" {
		return nil, nil, errors.New("Wi-Fi nécessite NetworkManager")
	}
	if !allowedFile(i.Manager, i.File) {
		return nil, nil, errors.New("fichier réseau généré, externe ou inconnu ; configuration conservée")
	}
	info, err := os.Lstat(m.path(i.File))
	if err != nil || !info.Mode().IsRegular() || info.Size() > 256<<10 {
		return nil, nil, errors.New("fichier réseau non régulier ou trop volumineux")
	}
	before, err := os.ReadFile(m.path(i.File))
	if err != nil {
		return nil, nil, err
	}
	if strings.Contains(strings.ToLower(string(before)), "generated") || strings.Contains(strings.ToLower(string(before)), "cloud-init") {
		return nil, nil, errors.New("fichier réseau généré : intervention dans son outil de configuration requise")
	}
	var after string
	if i.Manager == "systemd-networkd" {
		// DNS= is only effective with the host resolver integration; never rewrite resolv.conf.
		resolver, err := filepath.EvalSymlinks(m.path("/etc/resolv.conf"))
		if err != nil || !strings.Contains(resolver, "/run/systemd/resolve/") {
			return nil, nil, errors.New("systemd-networkd nécessite systemd-resolved pour gérer les DNS par interface")
		}
		for _, dir := range []string{"/etc/systemd/network", "/run/systemd/network", "/usr/lib/systemd/network"} {
			matches, _ := filepath.Glob(m.path(filepath.Join(dir, filepath.Base(i.File)+".d", "*.conf")))
			if len(matches) > 0 {
				return nil, nil, errors.New("drop-ins networkd présents ; configuration complexe conservée")
			}
		}
		after, err = renderNetworkd(string(before), r)
	} else {
		resolver := false
		for _, path := range []string{"/sbin/resolvconf", "/usr/sbin/resolvconf"} {
			if info, e := os.Stat(m.path(path)); e == nil && info.Mode().Perm()&0111 != 0 {
				resolver = true
			}
		}
		if _, e := os.Stat(m.path("/etc/network/if-up.d/000resolvconf")); e != nil {
			resolver = false
		}
		if !resolver {
			return nil, nil, errors.New("ifupdown nécessite resolvconf et son hook if-up.d/000resolvconf pour gérer les DNS par interface")
		}
		if _, e := m.ifupConfig(i.File, before); e != nil {
			return nil, nil, e
		}
		after, err = renderIfup(string(before), r)
	}
	if err != nil {
		return nil, nil, err
	}
	p.File = i.File
	p.Before = before
	p.After = []byte(after)
	p.AfterHash = digest([]byte(after))
	p.FileMode = uint32(info.Mode().Perm())
	return p, func(ctx context.Context) error {
		now, e := os.ReadFile(m.path(p.File))
		if e != nil || digest(now) != digest(p.Before) {
			return errors.New("configuration réseau modifiée depuis sa lecture")
		}
		if e = atomicfile.Write(m.path(p.File), []byte(after), os.FileMode(p.FileMode)); e != nil {
			return e
		}
		return m.reload(ctx, p)
	}, nil
}
func renderIfup(before string, r Request) (string, error) {
	// dns-nameservers is merged with dhclient data by resolvconf, not an override.
	if r.Mode == "dhcp" && len(r.DNS) > 0 {
		return "", errors.New("DNS manuels avec DHCP non pris en charge par ifupdown ; utilisez une IP fixe ou configurez le client DHCP sur l'hôte")
	}
	start, end, count := ifupRange(before, r.Interface)
	if count != 1 {
		return "", errors.New("strophe ifupdown IPv4 ambiguë")
	}
	lines := strings.Split(before, "\n")
	header := strings.Fields(lines[start])
	if len(header) != 4 || (header[3] != "static" && header[3] != "dhcp") {
		return "", errors.New("méthode ifupdown non prise en charge")
	}
	// Refuse hooks/aliases/routes that cannot be reconciled safely with a new subnet.
	for _, line := range lines[start+1 : end] {
		f := strings.Fields(line)
		if len(f) == 0 || strings.HasPrefix(f[0], "#") {
			continue
		}
		switch f[0] {
		case "address", "netmask", "gateway", "dns-nameservers", "dns-search", "metric":
		default:
			return "", errors.New("options ifupdown personnalisées ; intervention locale nécessaire")
		}
	}
	stanza := []string{"iface " + r.Interface + " inet " + r.Mode}
	dns := append([]string{}, r.DNS...)
	for _, line := range lines[start+1 : end] {
		f := strings.Fields(line)
		if len(f) > 1 && f[0] == "dns-nameservers" {
			for _, value := range f[1:] {
				ip, err := netip.ParseAddr(value)
				if err == nil && ip.Is6() {
					dns = append(dns, value)
				}
			}
		}
	}
	if r.Mode == "static" {
		stanza = append(stanza, "    address "+r.Address, "    gateway "+r.Gateway)
	}
	if len(dns) > 0 {
		stanza = append(stanza, "    dns-nameservers "+strings.Join(dns, " "))
	}
	// Preserve comments, search domains and metrics; leave every other stanza byte-for-byte.
	for _, line := range lines[start+1 : end] {
		f := strings.Fields(line)
		if len(f) == 0 || strings.HasPrefix(f[0], "#") || f[0] == "dns-search" || f[0] == "metric" {
			stanza = append(stanza, line)
		}
	}
	return strings.Join(append(append(lines[:start:start], stanza...), lines[end:]...), "\n"), nil
}
func renderNetworkd(before string, r Request) (string, error) {
	lines := strings.Split(before, "\n")
	section := ""
	matchName := ""
	matchCount := 0
	networkCount := 0
	ipv6DHCP := false
	for _, line := range lines {
		s := strings.TrimSpace(line)
		if s == "" || strings.HasPrefix(s, "#") || strings.HasPrefix(s, ";") {
			continue
		}
		if strings.HasPrefix(s, "[") {
			section = s
			if section == "[Match]" {
				matchCount++
			}
			if section == "[Network]" {
				networkCount++
			}
			if section != "[Match]" && section != "[Network]" && section != "[Link]" && section != "[DHCPv4]" && section != "[DHCPv6]" {
				return "", errors.New("sections networkd personnalisées ; configuration conservée")
			}
			continue
		}
		k, v, ok := strings.Cut(s, "=")
		if !ok || strings.Contains(v, "\\") {
			return "", errors.New("syntaxe networkd complexe non prise en charge")
		}
		if section == "[Match]" {
			if k != "Name" {
				return "", errors.New("correspondance networkd non exclusive")
			}
			if matchName != "" {
				return "", errors.New("plusieurs critères Name dans le fichier networkd")
			}
			matchName = v
		}
		if section == "[Network]" {
			switch k {
			case "DHCP":
				ipv6DHCP = v == "yes" || v == "ipv6"
			case "Address", "Gateway":
				if strings.Fields(v) == nil {
					return "", errors.New("adresse networkd vide")
				}
				if !strings.Contains(v, ":") {
					if k == "Address" {
						if _, err := netip.ParsePrefix(v); err != nil {
							return "", errors.New("adresse networkd non prise en charge")
						}
					}
				}
			case "DNS", "Domains", "IPv6AcceptRA", "LinkLocalAddressing", "IPv6PrivacyExtensions":
			default:
				return "", errors.New("options networkd personnalisées ; configuration conservée")
			}
		}
	}
	if matchCount != 1 || networkCount != 1 || matchName != r.Interface {
		return "", errors.New("le fichier networkd doit cibler uniquement Name=" + r.Interface)
	}
	out := []string{}
	section = ""
	dhcp4Section := false
	for _, line := range lines {
		s := strings.TrimSpace(line)
		if strings.HasPrefix(s, "[") {
			section = s
		}
		k, v, ok := strings.Cut(s, "=")
		if section == "[DHCPv4]" && k == "UseDNS" && ok {
			continue
		}
		if section == "[Network]" && ok {
			if k == "DHCP" || (k == "Address" || k == "Gateway") && !strings.Contains(v, ":") {
				continue
			}
			if k == "DNS" {
				for _, dns := range strings.Fields(v) {
					ip, e := netip.ParseAddr(dns)
					if e != nil {
						return "", errors.New("DNS networkd non pris en charge")
					}
					if ip.Is6() {
						out = append(out, "DNS="+dns)
					}
				}
				continue
			}
		}
		out = append(out, line)
		if s == "[DHCPv4]" {
			dhcp4Section = true
			out = append(out, "UseDNS="+networkdUseDNS(r))
		}
		if s == "[Network]" {
			dhcp := "no"
			if ipv6DHCP {
				dhcp = "ipv6"
			}
			if r.Mode == "dhcp" {
				dhcp = "ipv4"
				if ipv6DHCP {
					dhcp = "yes"
				}
			}
			out = append(out, "DHCP="+dhcp)
			if r.Mode == "static" {
				out = append(out, "Address="+r.Address, "Gateway="+r.Gateway)
			}
			for _, dns := range r.DNS {
				out = append(out, "DNS="+dns)
			}
		}
	}
	if !dhcp4Section {
		out = append(out, "", "[DHCPv4]", "UseDNS="+networkdUseDNS(r), "")
	}
	return strings.Join(out, "\n"), nil
}
func networkdUseDNS(r Request) string {
	if len(r.DNS) > 0 {
		return "no"
	}
	return "yes"
}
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
		if p.OldProfile != "" {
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

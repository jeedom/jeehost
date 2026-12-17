package network

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// Legacy formats are read only for one-time import. All new profiles and all
// ordinary network changes use NetworkManager exclusively.
type importedIP struct {
	Method    string   `json:"method"`
	Addresses []string `json:"addresses,omitempty"`
	Gateway   string   `json:"gateway,omitempty"`
	DNS       []string `json:"dns,omitempty"`
	Search    []string `json:"search,omitempty"`
	Metric    int64    `json:"metric"`
	IgnoreDNS bool     `json:"ignore_dns,omitempty"`
}
type importedProfile struct {
	Name     string     `json:"name"`
	UUID     string     `json:"uuid"`
	IPv4     importedIP `json:"ipv4"`
	IPv6     importedIP `json:"ipv6"`
	MTU      int        `json:"mtu,omitempty"`
	MAC      string     `json:"mac,omitempty"`
	Required bool       `json:"required,omitempty"`
}
type sourceRevision struct {
	Path string `json:"path"`
	Hash string `json:"hash"`
}

func newImported(name string) importedProfile {
	return importedProfile{Name: name, IPv4: importedIP{Method: "auto", Metric: -1}, IPv6: importedIP{Method: "auto", Metric: -1}}
}
func (m *Manager) sourceFile(path string) (string, error) {
	info, err := os.Lstat(m.path(path))
	if err != nil || !info.Mode().IsRegular() || info.Size() > 64<<10 {
		return "", fmt.Errorf("configuration réseau non régulière, absente ou trop volumineuse : %s", path)
	}
	b, err := os.ReadFile(m.path(path))
	if err != nil {
		return "", err
	}
	text := string(b)
	if strings.Contains(strings.ToLower(text), "generated") || strings.Contains(strings.ToLower(text), "cloud-init") {
		return "", fmt.Errorf("configuration générée (%s) : migration automatique refusée", path)
	}
	return text, nil
}

func parseIfupImport(text string, ignored ...map[string]bool) (map[string]*importedProfile, error) {
	profiles := map[string]*importedProfile{}
	families := map[string]bool{}
	var current *importedIP
	var p *importedProfile
	mask := ""
	finish := func() error {
		if current != nil && mask != "" {
			if len(current.Addresses) != 1 || strings.Contains(current.Addresses[0], "/") {
				return errors.New("masque ifupdown ambigu")
			}
			if strings.Contains(current.Addresses[0], ":") {
				n, err := strconv.Atoi(mask)
				if err != nil || n < 1 || n > 128 {
					return errors.New("préfixe IPv6 invalide")
				}
				current.Addresses[0] += "/" + mask
			} else {
				ip := net.ParseIP(mask).To4()
				if ip == nil {
					return errors.New("masque ifupdown invalide")
				}
				ones, bits := net.IPMask(ip).Size()
				if bits != 32 {
					return errors.New("masque ifupdown non contigu")
				}
				current.Addresses[0] += fmt.Sprintf("/%d", ones)
			}
		}
		mask = ""
		return nil
	}
	for _, line := range strings.Split(text, "\n") {
		line, _, _ = strings.Cut(line, "#")
		f := strings.Fields(line)
		if len(f) == 0 {
			continue
		}
		if strings.Contains(line, "\\") {
			return nil, errors.New("continuation ifupdown non prise en charge")
		}
		if f[0] == "mapping" || f[0] == "rename" {
			return nil, errors.New("mapping/renommage ifupdown : migration automatique refusée")
		}
		if f[0] == "iface" || f[0] == "auto" || strings.HasPrefix(f[0], "allow-") || f[0] == "source" || f[0] == "source-directory" {
			if err := finish(); err != nil {
				return nil, err
			}
			current = nil
			p = nil
			if f[0] != "iface" {
				continue
			}
			if len(f) != 4 {
				return nil, errors.New("strophe ifupdown invalide")
			}
			if f[1] == "lo" || (len(ignored) > 0 && ignored[0][f[1]]) {
				continue
			}
			if !interfacePattern.MatchString(f[1]) || (f[2] != "inet" && f[2] != "inet6") {
				return nil, errors.New("interface/famille ifupdown non prise en charge")
			}
			key := f[1] + "/" + f[2]
			if families[key] {
				return nil, errors.New("plusieurs strophes pour la même interface et famille")
			}
			families[key] = true
			p = profiles[f[1]]
			if p == nil {
				v := newImported(f[1])
				p = &v
				profiles[f[1]] = p
			}
			current = &p.IPv4
			if f[2] == "inet6" {
				current = &p.IPv6
			}
			switch f[3] {
			case "dhcp":
				current.Method = "auto"
				if f[2] == "inet6" {
					current.Method = "dhcp"
				}
			case "auto":
				if f[2] != "inet6" {
					return nil, errors.New("méthode IPv4 inconnue")
				}
				current.Method = "auto"
			case "static":
				current.Method = "manual"
			default:
				return nil, errors.New("méthode ifupdown personnalisée : migration refusée")
			}
			continue
		}
		if current == nil {
			continue
		}
		if len(f) < 2 {
			return nil, errors.New("option ifupdown vide")
		}
		switch f[0] {
		case "address":
			current.Addresses = append(current.Addresses, f[1:]...)
		case "netmask":
			mask = f[1]
		case "gateway":
			if len(f) != 2 || current.Gateway != "" {
				return nil, errors.New("passerelle ifupdown ambiguë")
			}
			current.Gateway = f[1]
		case "dns-nameservers":
			for _, value := range f[1:] {
				ip, err := netip.ParseAddr(value)
				if err != nil {
					return nil, errors.New("DNS ifupdown invalide")
				}
				if ip.Is4() {
					p.IPv4.DNS = append(p.IPv4.DNS, value)
				} else {
					p.IPv6.DNS = append(p.IPv6.DNS, value)
				}
			}
		case "dns-search":
			current.Search = append(current.Search, f[1:]...)
		case "metric":
			n, err := strconv.ParseInt(f[1], 10, 64)
			if err != nil || n < 0 || n > 4294967295 {
				return nil, errors.New("métrique ifupdown invalide")
			}
			current.Metric = n
		case "mtu":
			n, err := strconv.Atoi(f[1])
			if err != nil || n < 68 || n > 65535 {
				return nil, errors.New("MTU ifupdown invalide")
			}
			p.MTU = n
		case "hwaddress":
			if len(f) != 3 || f[1] != "ether" {
				return nil, errors.New("adresse MAC ifupdown non prise en charge")
			}
			p.MAC = f[2]
		default:
			return nil, fmt.Errorf("option ifupdown %s non importable ; réseau conservé", f[0])
		}
	}
	if err := finish(); err != nil {
		return nil, err
	}
	for _, p := range profiles {
		for _, ip := range []*importedIP{&p.IPv4, &p.IPv6} {
			for _, a := range ip.Addresses {
				if !strings.Contains(a, "/") {
					return nil, errors.New("adresse statique sans masque/préfixe explicite : migration refusée")
				}
			}
		}
	}
	return profiles, nil
}

func parseNetworkdImport(text, name string) (importedProfile, error) {
	p := newImported(name)
	p.IPv4.Method = "disabled"
	section := ""
	matched := false
	matches := 0
	networks := 0
	dhcp := "no"
	acceptRA := true
	for _, line := range strings.Split(text, "\n") {
		s := strings.TrimSpace(line)
		if s == "" || strings.HasPrefix(s, "#") || strings.HasPrefix(s, ";") {
			continue
		}
		if strings.HasPrefix(s, "[") {
			section = s
			if s == "[Match]" {
				matches++
			}
			if s == "[Network]" {
				networks++
			}
			if s != "[Match]" && s != "[Network]" && s != "[Link]" && s != "[DHCPv4]" && s != "[DHCPv6]" {
				return p, errors.New("sections networkd complexes : migration refusée")
			}
			continue
		}
		k, v, ok := strings.Cut(s, "=")
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		if !ok || strings.Contains(v, "\\") {
			return p, errors.New("syntaxe networkd non prise en charge")
		}
		switch section {
		case "[Match]":
			if k != "Name" {
				return p, fmt.Errorf("critère %q non pris en charge dans [Match], seul Name= est accepté", k+"=")
			}
			for _, pattern := range strings.Fields(v) {
				if strings.HasPrefix(pattern, "!") {
					return p, errors.New("sélection networkd négative")
				}
				match, err := filepath.Match(pattern, name)
				if err != nil {
					return p, err
				}
				matched = matched || match
			}
		case "[Network]":
			switch k {
			case "DHCP":
				if v != "yes" && v != "no" && v != "ipv4" && v != "ipv6" {
					return p, errors.New("mode DHCP networkd inconnu")
				}
				dhcp = v
			case "IPv6AcceptRA":
				if v != "yes" && v != "no" {
					return p, errors.New("mode RA networkd inconnu")
				}
				acceptRA = v == "yes"
			case "Address":
				for _, a := range strings.Fields(v) {
					if strings.Contains(a, ":") {
						p.IPv6.Addresses = append(p.IPv6.Addresses, a)
					} else {
						p.IPv4.Addresses = append(p.IPv4.Addresses, a)
					}
				}
			case "Gateway":
				if strings.Contains(v, ":") {
					if p.IPv6.Gateway != "" {
						return p, errors.New("plusieurs passerelles IPv6")
					}
					p.IPv6.Gateway = v
				} else {
					if p.IPv4.Gateway != "" {
						return p, errors.New("plusieurs passerelles IPv4")
					}
					p.IPv4.Gateway = v
				}
			case "DNS":
				for _, s := range strings.Fields(v) {
					ip, e := netip.ParseAddr(s)
					if e != nil {
						return p, errors.New("DNS networkd invalide")
					}
					if ip.Is4() {
						p.IPv4.DNS = append(p.IPv4.DNS, s)
					} else {
						p.IPv6.DNS = append(p.IPv6.DNS, s)
					}
				}
			case "Domains":
				p.IPv4.Search = append(p.IPv4.Search, strings.Fields(v)...)
				p.IPv6.Search = append(p.IPv6.Search, strings.Fields(v)...)
			default:
				return p, fmt.Errorf("option networkd %s non importable ; réseau conservé", k)
			}
		case "[Link]":
			if k != "MTUBytes" {
				return p, errors.New("option de lien networkd non importable")
			}
			n, e := strconv.Atoi(v)
			if e != nil || n < 68 || n > 65535 {
				return p, errors.New("MTU networkd invalide")
			}
			p.MTU = n
		case "[DHCPv4]", "[DHCPv6]":
			ip := &p.IPv4
			if section == "[DHCPv6]" {
				ip = &p.IPv6
			}
			switch k {
			case "UseDNS":
				if v != "yes" && v != "no" {
					return p, errors.New("UseDNS networkd invalide")
				}
				ip.IgnoreDNS = v == "no"
			case "RouteMetric":
				n, e := strconv.ParseInt(v, 10, 64)
				if e != nil || n < 0 || n > 4294967295 {
					return p, errors.New("métrique networkd invalide")
				}
				ip.Metric = n
			default:
				return p, errors.New("options DHCP networkd personnalisées : migration refusée")
			}
		default:
			return p, errors.New("option networkd hors section")
		}
	}
	if !matched || matches != 1 || networks != 1 {
		return p, errors.New("fichier networkd ne correspondant pas à l’interface")
	}
	if dhcp == "yes" || dhcp == "ipv4" {
		p.IPv4.Method = "auto"
	} else if len(p.IPv4.Addresses) > 0 {
		p.IPv4.Method = "manual"
	}
	if !acceptRA {
		p.IPv6.Method = "link-local"
		if dhcp == "yes" || dhcp == "ipv6" {
			p.IPv6.Method = "dhcp"
		} else if len(p.IPv6.Addresses) > 0 {
			p.IPv6.Method = "manual"
		}
	}
	return p, nil
}

var searchDomain = regexp.MustCompile(`^~?[a-zA-Z0-9_.-]{1,253}$`)

func validateImported(p importedProfile) error {
	if !interfacePattern.MatchString(p.Name) || p.Name == "lo" || p.MTU < 0 || p.MTU > 65535 {
		return errors.New("interface importée invalide")
	}
	if p.MAC != "" {
		mac, err := net.ParseMAC(p.MAC)
		if err != nil || len(mac) != 6 {
			return errors.New("adresse MAC importée invalide")
		}
	}
	for family, ip := range []importedIP{p.IPv4, p.IPv6} {
		if ip.Method != "auto" && ip.Method != "manual" && ip.Method != "disabled" && !(family == 1 && (ip.Method == "dhcp" || ip.Method == "link-local")) {
			return errors.New("méthode IP importée invalide")
		}
		if ip.Metric < -1 || ip.Metric > 4294967295 {
			return errors.New("métrique importée invalide")
		}
		if ip.Method == "disabled" && (len(ip.Addresses) > 0 || ip.Gateway != "" || len(ip.DNS) > 0) {
			return errors.New("configuration d’une famille IP désactivée non importable")
		}
		if ip.Method == "manual" && len(ip.Addresses) == 0 {
			return errors.New("adresse statique absente dans la configuration source")
		}
		for _, a := range ip.Addresses {
			v, err := netip.ParsePrefix(a)
			if err != nil || v.Addr().Is4() != (family == 0) || !v.Addr().IsGlobalUnicast() {
				return errors.New("adresse IP importée invalide")
			}
		}
		if ip.Gateway != "" {
			g, err := netip.ParseAddr(ip.Gateway)
			if err != nil || g.Is4() != (family == 0) || (!g.IsGlobalUnicast() && !g.IsLinkLocalUnicast()) {
				return errors.New("passerelle importée invalide")
			}
		}
		for _, d := range ip.DNS {
			v, err := netip.ParseAddr(d)
			if err != nil || v.Is4() != (family == 0) || !v.IsGlobalUnicast() {
				return errors.New("DNS importé invalide")
			}
		}
		for _, d := range ip.Search {
			if !searchDomain.MatchString(d) {
				return errors.New("domaine de recherche importé invalide")
			}
		}
		if len(ip.Addresses) > 16 || len(ip.DNS) > 8 || len(ip.Search) > 8 {
			return errors.New("configuration importée trop volumineuse")
		}
	}
	return nil
}
func importKeyfile(p importedProfile) []byte {
	s := fmt.Sprintf("[connection]\nid=jeehost-import-%s\nuuid=%s\ntype=ethernet\ninterface-name=%s\nautoconnect=true\nautoconnect-priority=999\n\n[ethernet]\ncloned-mac-address=%s\n", p.UUID, p.UUID, p.Name, "preserve")
	if p.MAC != "" {
		s = strings.Replace(s, "cloned-mac-address=preserve", "cloned-mac-address="+p.MAC, 1)
	}
	if p.MTU > 0 {
		s += fmt.Sprintf("mtu=%d\n", p.MTU)
	}
	for n, ip := range []importedIP{p.IPv4, p.IPv6} {
		s += fmt.Sprintf("\n[ipv%d]\nmethod=%s\nroute-metric=%d\n", 4+n*2, ip.Method, ip.Metric)
		if n == 0 && ip.Method == "auto" {
			s += "dhcp-client-id=mac\n"
		}
		for i, a := range ip.Addresses {
			s += fmt.Sprintf("address%d=%s\n", i+1, a)
		}
		if ip.Gateway != "" {
			s += "gateway=" + ip.Gateway + "\n"
		}
		if len(ip.DNS) > 0 {
			s += "dns=" + strings.Join(ip.DNS, ";") + ";\n"
		}
		if len(ip.Search) > 0 {
			s += "dns-search=" + strings.Join(ip.Search, ";") + ";\n"
		}
		if ip.IgnoreDNS {
			s += "ignore-auto-dns=true\n"
		}
	}
	return []byte(s)
}

package network

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

func (m *Manager) path(s string) string { return filepath.Join(m.Root, s) }
func (m *Manager) read(s string) string {
	b, _ := os.ReadFile(m.path(s))
	return strings.TrimSpace(strings.TrimRight(string(b), "\x00"))
}
func (m *Manager) Luna() bool {
	// Vendor identity, not a hostname, architecture, or generic Rockchip model.
	for _, p := range []string{"/proc/device-tree/model", "/sys/firmware/devicetree/base/model", "/etc/jeedom/board"} {
		s := strings.ToLower(m.read(p))
		if s == "jeedom luna" || s == "jeedom-luna" || s == "luna" {
			return true
		}
	}
	// Jeedom factory images carry /etc/jeedom.conf; only an explicit hardware key counts.
	for _, line := range strings.Split(m.read("/etc/jeedom.conf"), "\n") {
		k, v, ok := strings.Cut(line, "=")
		if ok && strings.TrimSpace(k) == "hardware_name" && strings.EqualFold(strings.Trim(strings.TrimSpace(v), "\"'"), "luna") {
			return true
		}
	}
	// Factory Luna tools plus its physical six-LED driver identify images whose
	// device-tree only contains the generic SoC name. No hostname fallback.
	factory := true
	for _, p := range []string{"/usr/bin/batterySwitch", "/usr/bin/jeedomLTE", "/sys/class/leds/led0/rgb_value", "/sys/class/leds/led5/rgb_value"} {
		if _, err := os.Stat(m.path(p)); err != nil {
			factory = false
		}
	}
	return factory
}
func (m *Manager) physical(name string) bool {
	if !interfacePattern.MatchString(name) || name == "lo" {
		return false
	}
	if _, err := os.Stat(m.path("/sys/class/net/" + name + "/device")); err != nil {
		return false
	}
	if _, err := os.Lstat(m.path("/sys/class/net/" + name + "/master")); err == nil {
		return false
	}
	return true
}
func (m *Manager) nm(ctx context.Context, args ...string) (string, error) {
	return m.Run(ctx, "nmcli", append([]string{"--wait", "15", "--terse", "--escape", "no"}, args...)...)
}
func (m *Manager) nmField(ctx context.Context, field, uuid string) (string, error) {
	return m.nm(ctx, "--get-values", field, "connection", "show", "uuid", uuid)
}
func (m *Manager) managed(ctx context.Context, name string) Interface {
	i := Interface{Name: name, Addresses: []string{}, DNS: []string{}, Mode: "unknown"}
	_, err := os.Stat(m.path("/sys/class/net/" + name + "/wireless"))
	i.Wireless = err == nil
	if nic, err := net.InterfaceByName(name); err == nil {
		i.Up = nic.Flags&net.FlagUp != 0
		addresses, _ := nic.Addrs()
		for _, a := range addresses {
			i.Addresses = append(i.Addresses, a.String())
		}
	}
	state, nmErr := m.nm(ctx, "--get-values", "GENERAL.STATE", "device", "show", name)
	nmManaged := nmErr == nil && state != "" && !strings.HasPrefix(state, "10 ") && state != "10"
	linkState := parseEnvironment(m.read("/run/systemd/netif/links/" + m.read("/sys/class/net/"+name+"/ifindex")))
	networkFile := linkState["NETWORK_FILE"]
	ndManaged := networkFile != "" && linkState["SETUP_STATE"] != "unmanaged"
	file, _, ifErr := m.ifupFile(name)
	ifManaged := ifErr == nil && file != ""
	count := 0
	for _, v := range []bool{nmManaged, ndManaged, ifManaged} {
		if v {
			count++
		}
	}
	if count > 1 {
		i.Reason = "Plusieurs gestionnaires déclarent cette interface ; configuration conservée."
		return i
	}
	switch {
	case nmManaged:
		i.Manager = "NetworkManager"
		i.Profile, _ = m.nm(ctx, "--get-values", "GENERAL.CON-UUID", "device", "show", name)
		if i.Profile == "--" {
			i.Profile = ""
		}
		if i.Profile != "" && !uuidPattern.MatchString(i.Profile) {
			i.Reason = "Identité du profil NetworkManager invalide"
			return i
		}
		if i.Profile != "" {
			i.Mode, _ = m.nmField(ctx, "ipv4.method", i.Profile)
			i.Mode = strings.NewReplacer("auto", "dhcp", "manual", "static").Replace(i.Mode)
			if i.Wireless {
				i.SSID, _ = m.nmField(ctx, "802-11-wireless.ssid", i.Profile)
				signals, _ := m.nm(ctx, "--fields", "IN-USE,SIGNAL", "device", "wifi", "list", "ifname", name, "--rescan", "no")
				for _, line := range strings.Split(signals, "\n") {
					if s, ok := strings.CutPrefix(line, "*:"); ok {
						i.Signal, _ = strconv.Atoi(s)
					}
				}
			}
		}
		dns, _ := m.nm(ctx, "--get-values", "IP4.DNS", "device", "show", name)
		i.DNS = nonemptyLines(dns)
		i.Gateway, _ = m.nm(ctx, "--get-values", "IP4.GATEWAY", "device", "show", name)
		if i.Gateway == "--" {
			i.Gateway = ""
		}
	case ndManaged:
		i.Manager = "systemd-networkd"
		i.File = networkFile
		conf := m.read(networkFile)
		for _, line := range strings.Split(conf, "\n") {
			k, v, _ := strings.Cut(strings.TrimSpace(line), "=")
			if k == "DHCP" {
				if v == "yes" || v == "ipv4" {
					i.Mode = "dhcp"
				} else {
					i.Mode = "static"
				}
			}
			if k == "Gateway" && !strings.Contains(v, ":") {
				i.Gateway = v
			}
			if k == "DNS" {
				for _, dns := range strings.Fields(v) {
					if !strings.Contains(dns, ":") {
						i.DNS = append(i.DNS, dns)
					}
				}
			}
		}
	case ifManaged:
		i.Manager = "ifupdown"
		i.File = file
		_, stanza, _ := m.ifupFile(name)
		fields := strings.Fields(strings.Split(stanza, "\n")[0])
		if len(fields) == 4 {
			i.Mode = fields[3]
			if i.Mode == "static" {
				i.Mode = "static"
			}
		}
		for _, line := range strings.Split(stanza, "\n") {
			f := strings.Fields(line)
			if len(f) > 1 {
				if f[0] == "gateway" {
					i.Gateway = f[1]
				}
				if f[0] == "dns-nameservers" {
					i.DNS = f[1:]
				}
			}
		}
	default:
		i.Reason = "Gestionnaire réseau non identifié ; aucune modification possible."
	}
	if len(i.Gateway) == 0 {
		routes, _ := m.Run(ctx, "ip", "-j", "-4", "route", "show", "default", "dev", name)
		var rr []struct {
			Gateway string `json:"gateway"`
		}
		if json.Unmarshal([]byte(routes), &rr) == nil && len(rr) > 0 {
			i.Gateway = rr[0].Gateway
		}
	}
	if i.Wireless && !m.Luna() {
		i.Reason = "La gestion Wi-Fi est réservée aux Luna reconnues."
	}
	return i
}
func parseEnvironment(data string) map[string]string {
	v := map[string]string{}
	for _, line := range strings.Split(data, "\n") {
		k, s, ok := strings.Cut(line, "=")
		if ok {
			v[k] = strings.Trim(s, "\"")
		}
	}
	return v
}
func nonemptyLines(s string) []string {
	r := []string{}
	for _, line := range strings.Split(s, "\n") {
		if line != "" && line != "--" {
			r = append(r, line)
		}
	}
	return r
}
func (m *Manager) Inspect(ctx context.Context) Report {
	report := Report{Luna: m.Luna(), Interfaces: []Interface{}, Scans: m.Scans()}
	entries, err := os.ReadDir(m.path("/sys/class/net"))
	if err != nil {
		report.Error = "Interfaces de l'hôte indisponibles"
		return report
	}
	for _, e := range entries {
		if m.physical(e.Name()) {
			report.Interfaces = append(report.Interfaces, m.managed(ctx, e.Name()))
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	p, err := m.load()
	if err != nil {
		report.Error = err.Error()
	} else if p != nil {
		report.Pending = p.Public()
	}
	return report
}
func (m *Manager) Scan(ctx context.Context, name string) ([]AccessPoint, error) {
	if !m.Luna() {
		return nil, errors.New("Wi-Fi disponible uniquement sur une Luna reconnue")
	}
	if !m.physical(name) {
		return nil, errors.New("interface physique introuvable")
	}
	i := m.managed(ctx, name)
	if !i.Wireless || i.Manager != "NetworkManager" || i.Reason != "" {
		return nil, errors.New("interface Wi-Fi NetworkManager requise")
	}
	// Escaped terse fields preserve colons and backslashes inside SSIDs.
	output, err := m.Run(ctx, "nmcli", "--wait", "15", "--terse", "--escape", "yes", "--fields", "IN-USE,SSID,SIGNAL,SECURITY", "device", "wifi", "list", "ifname", name, "--rescan", "yes")
	if err != nil {
		return nil, errors.New("recherche Wi-Fi impossible ; vérifiez la radio et NetworkManager")
	}
	aps := []AccessPoint{}
	seen := map[string]bool{}
	for _, line := range strings.Split(output, "\n") {
		f := splitTerse(line)
		if len(f) != 4 || f[1] == "" {
			continue
		}
		key := f[1] + "\x00" + f[3]
		if seen[key] {
			continue
		}
		seen[key] = true
		signal, _ := strconv.Atoi(f[2])
		aps = append(aps, AccessPoint{f[1], signal, f[3], f[0] == "*"})
	}
	return aps, nil
}
func splitTerse(s string) []string {
	result := []string{}
	var b strings.Builder
	escape := false
	for _, c := range s {
		if escape {
			b.WriteRune(c)
			escape = false
		} else if c == '\\' {
			escape = true
		} else if c == ':' {
			result = append(result, b.String())
			b.Reset()
		} else {
			b.WriteRune(c)
		}
	}
	return append(result, b.String())
}

// Follow only explicit ifupdown sources; no edits to unreferenced snippets.
func (m *Manager) ifupFiles() ([]string, error) {
	result := []string{}
	seen := map[string]bool{}
	var visit func(string) error
	visit = func(path string) error {
		if seen[path] {
			return nil
		}
		seen[path] = true
		if len(seen) > 64 {
			return errors.New("trop de fichiers ifupdown")
		}
		b, err := os.ReadFile(m.path(path))
		if err != nil {
			return err
		}
		result = append(result, path)
		for _, line := range strings.Split(string(b), "\n") {
			f := strings.Fields(line)
			if len(f) != 2 || (f[0] != "source" && f[0] != "source-directory") {
				continue
			}
			pattern := f[1]
			if !filepath.IsAbs(pattern) {
				pattern = filepath.Join(filepath.Dir(path), pattern)
			}
			if f[0] == "source-directory" {
				pattern = filepath.Join(pattern, "*")
			}
			if !strings.HasPrefix(pattern, "/etc/network/") {
				return errors.New("source ifupdown externe non prise en charge")
			}
			matches, e := filepath.Glob(m.path(pattern))
			if e != nil {
				return e
			}
			for _, match := range matches {
				rel, e := filepath.Rel(m.Root, match)
				if e != nil {
					return e
				}
				if e = visit("/" + rel); e != nil {
					return e
				}
			}
		}
		return nil
	}
	if err := visit("/etc/network/interfaces"); err != nil {
		return nil, err
	}
	return result, nil
}
func (m *Manager) ifupFile(name string) (string, string, error) {
	files, err := m.ifupFiles()
	if err != nil {
		return "", "", err
	}
	file, stanza := "", ""
	for _, p := range files {
		data := m.read(p)
		start, end, count := ifupRange(data, name)
		if count > 1 || count == 1 && file != "" {
			return "", "", fmt.Errorf("plusieurs strophes IPv4 pour %s", name)
		}
		if count == 1 {
			file, stanza = p, strings.Join(strings.Split(data, "\n")[start:end], "\n")
		}
	}
	if file == "" {
		return "", "", errors.New("interface ifupdown absente")
	}
	return file, stanza, nil
}
func ifupRange(data, name string) (start, end, count int) {
	lines := strings.Split(data, "\n")
	end = len(lines)
	active := false
	for n, line := range lines {
		f := strings.Fields(line)
		if len(f) == 0 || strings.HasPrefix(f[0], "#") {
			continue
		}
		top := f[0] == "iface" || f[0] == "auto" || strings.HasPrefix(f[0], "allow-") || f[0] == "source" || f[0] == "source-directory" || f[0] == "mapping"
		if active && top {
			end = n
			active = false
		}
		if len(f) >= 3 && f[0] == "iface" && f[1] == name && f[2] == "inet" {
			start = n
			end = len(lines)
			count++
			active = true
		}
	}
	return
}

// CheckTarget provides immediate read-only feedback before starting a task.
// The manager repeats its checks under the common operation lock before writes.
func (m *Manager) CheckTarget(r Request) error {
	if !m.physical(r.Interface) {
		return errors.New("interface physique absente ou rattachée à un bridge/bond")
	}
	if r.Action != "" {
		if !m.Luna() {
			return errors.New("Wi-Fi disponible uniquement sur une Luna reconnue")
		}
		if _, e := os.Stat(m.path("/sys/class/net/" + r.Interface + "/wireless")); e != nil {
			return errors.New("choisissez une interface Wi-Fi")
		}
	}
	return nil
}

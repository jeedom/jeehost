package network

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/netip"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
)

type HotspotClient struct {
	Name string `json:"name,omitempty"`
	MAC  string `json:"mac"`
	IP   string `json:"ip,omitempty"`
}

func clientMAC(value string) string {
	mac, err := net.ParseMAC(value)
	if err != nil || len(mac) != 6 || mac[0]&1 != 0 || mac.String() == "00:00:00:00:00:00" {
		return ""
	}
	return mac.String()
}

// A DHCP lease (or a stale neighbour) alone is never proof of association.
// Older drivers omit station flags; explicit negative flags exclude handshakes.
func hotspotStations(raw, name string) ([]HotspotClient, error) {
	clients := []HotspotClient{}
	seen := map[string]bool{}
	mac, rejected := "", false
	flush := func() {
		if mac != "" && !rejected && !seen[mac] {
			seen[mac] = true
			clients = append(clients, HotspotClient{MAC: mac})
		}
	}
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "Station ") {
			flush()
			mac, rejected = "", false
			fields := strings.Fields(line)
			if len(fields) != 4 || fields[2] != "(on" || fields[3] != name+")" || clientMAC(fields[1]) == "" {
				return nil, errors.New("liste des stations Wi-Fi invalide")
			}
			mac = clientMAC(fields[1])
		} else if key, value, ok := strings.Cut(line, ":"); ok && (key == "authorized" || key == "authenticated" || key == "associated") && strings.TrimSpace(value) == "no" {
			rejected = true
		} else if mac == "" && line != "" {
			return nil, errors.New("liste des stations Wi-Fi invalide")
		}
	}
	flush()
	if len(clients) > 256 {
		return nil, errors.New("trop de stations Wi-Fi")
	}
	sort.Slice(clients, func(i, j int) bool { return clients[i].MAC < clients[j].MAC })
	return clients, nil
}

func hotspotClientIP(value string, subnet netip.Prefix) string {
	ip, err := netip.ParseAddr(value)
	if err != nil || !ip.Is4() || !usable(ip) || !subnet.Contains(ip) || ip == subnet.Addr() || ip == subnet.Masked().Addr() || !subnet.Contains(ip.Next()) {
		return ""
	}
	return ip.String()
}

func hotspotLeases(raw string, subnet netip.Prefix, now time.Time) map[string]HotspotClient {
	result := map[string]HotspotClient{}
	for _, line := range strings.Split(raw, "\n") {
		f := strings.Fields(line)
		if len(f) != 5 {
			continue
		}
		expires, err := strconv.ParseInt(f[0], 10, 64)
		mac, ip := clientMAC(f[1]), hotspotClientIP(f[2], subnet)
		if err != nil || expires < 0 || expires != 0 && expires <= now.Unix() || mac == "" || ip == "" {
			continue
		}
		name := f[3]
		if name == "*" || len(name) > 253 || strings.ContainsFunc(name, unicode.IsControl) {
			name = ""
		}
		result[mac] = HotspotClient{Name: name, MAC: mac, IP: ip}
	}
	return result
}

func (m *Manager) readHotspotLeases(name string, subnet netip.Prefix) (map[string]HotspotClient, error) {
	f, err := os.Open(m.path("/var/lib/NetworkManager/dnsmasq-" + name + ".leases"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	const maxLeaseFile = 1 << 20
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxLeaseFile {
		return nil, errors.New("fichier de baux DHCP invalide")
	}
	data, err := io.ReadAll(io.LimitReader(f, maxLeaseFile+1))
	if err != nil || len(data) > maxLeaseFile {
		return nil, errors.New("lecture du fichier de baux DHCP impossible")
	}
	return hotspotLeases(string(data), subnet, m.Now()), nil
}

func (m *Manager) hotspotClients(ctx context.Context, name, address string) ([]HotspotClient, error) {
	if !interfacePattern.MatchString(name) {
		return nil, errors.New("interface du hotspot invalide")
	}
	subnet, err := netip.ParsePrefix(address)
	if err != nil || !subnet.Addr().Is4() {
		return nil, errors.New("sous-réseau du hotspot indisponible")
	}
	ctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	raw, err := m.Run(ctx, "iw", "dev", name, "station", "dump")
	if err != nil {
		return nil, errors.New("clients indisponibles : vérifiez le paquet iw et la prise en charge du pilote Wi-Fi")
	}
	clients, err := hotspotStations(raw, name)
	if err != nil {
		return nil, err
	}
	if len(clients) == 0 {
		return clients, nil
	}
	// NetworkManager's shared dnsmasq uses a separate lease file per interface.
	// Missing/expired leases leave names/IPs unknown, without hiding stations.
	leases, _ := m.readHotspotLeases(name, subnet)
	// Passive neighbour lookup also covers clients with static IPv4 addresses.
	var neighbours []struct {
		IP    string   `json:"dst"`
		MAC   string   `json:"lladdr"`
		Dev   string   `json:"dev"`
		State []string `json:"state"`
	}
	neighbourIPs := map[string]string{}
	if raw, e := m.Run(ctx, "ip", "-j", "-4", "neigh", "show", "dev", name); e == nil && json.Unmarshal([]byte(raw), &neighbours) == nil {
		for _, n := range neighbours {
			if n.Dev != "" && n.Dev != name {
				continue
			}
			valid := false
			for _, state := range n.State {
				switch state {
				case "REACHABLE", "STALE", "DELAY", "PROBE", "PERMANENT", "NOARP":
					valid = true
				}
			}
			if mac, ip := clientMAC(n.MAC), hotspotClientIP(n.IP, subnet); valid && mac != "" && ip != "" {
				neighbourIPs[mac] = ip
			}
		}
	}
	for index := range clients {
		client := &clients[index]
		if lease, ok := leases[client.MAC]; ok {
			client.Name, client.IP = lease.Name, lease.IP
		}
		if ip := neighbourIPs[client.MAC]; client.IP == "" && ip != "" {
			// Prefer a current DHCP lease to a potentially stale neighbour entry.
			client.IP = ip
		}
	}
	return clients, nil
}

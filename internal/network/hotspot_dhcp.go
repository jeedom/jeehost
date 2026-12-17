package network

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"

	"github.com/jeedom/jeehost/internal/atomicfile"
)

const (
	hotspotDHCPPath        = "/etc/NetworkManager/dnsmasq-shared.d/90-jeehost-hotspot.conf"
	hotspotDHCPHeader      = "# Jeehost hotspot DHCP "
	maxHotspotReservations = 253
)

type HotspotReservation struct {
	MAC string `json:"mac"`
	IP  string `json:"ip"`
}

type HotspotReservationUpdate struct {
	Profile string               `json:"profile"`
	Entries []HotspotReservation `json:"entries"`
}

func validateHotspotReservations(entries []HotspotReservation) error {
	if len(entries) > maxHotspotReservations {
		return errors.New("trop de réservations DHCP pour le hotspot")
	}
	macs, ips := map[string]bool{}, map[string]bool{}
	for _, entry := range entries {
		ip, err := netip.ParseAddr(entry.IP)
		if err != nil || !ip.Is4() || clientMAC(entry.MAC) != entry.MAC || entry.MAC == "" {
			return errors.New("chaque réservation DHCP exige une adresse MAC et une adresse IPv4 valides")
		}
		if macs[entry.MAC] || ips[entry.IP] {
			return errors.New("utilisez une adresse MAC et une IPv4 uniques pour chaque réservation DHCP")
		}
		macs[entry.MAC], ips[entry.IP] = true, true
	}
	return nil
}

type hotspotDHCPConfig struct {
	Interface string               `json:"interface"`
	Address   string               `json:"address"`
	Active    bool                 `json:"active"`
	Entries   []HotspotReservation `json:"entries"`
}

type hotspotDHCPChange struct {
	Before *hotspotDHCPConfig `json:"before,omitempty"`
	After  *hotspotDHCPConfig `json:"after"`
}

func (c *hotspotDHCPChange) validate(p *Pending) error {
	if c.Before.validate() != nil || c.After == nil || c.After.validate() != nil {
		return errors.New("restauration DHCP du hotspot invalide")
	}
	if p.Action == "hotspot" && c.After.Active && c.After.matches(p.Interface, p.ExpectedIP+"/24") {
		return nil
	}
	if p.Action == "hotspot-stop" && !c.After.Active && c.Before != nil && c.Before.Active {
		for _, profile := range p.WifiProfiles {
			if c.After.matches(profile.HotspotInterface, profile.HotspotNetwork) && c.Before.matches(profile.HotspotInterface, profile.HotspotNetwork) {
				return nil
			}
		}
	}
	return errors.New("restauration DHCP incompatible avec l’opération réseau")
}

func (c *hotspotDHCPConfig) matches(device, address string) bool {
	return c != nil && c.Interface == device && c.Address == address
}

func (c *hotspotDHCPConfig) validate() error {
	if c == nil {
		return nil
	}
	subnet, err := netip.ParsePrefix(c.Address)
	if !interfacePattern.MatchString(c.Interface) || err != nil || !subnet.Addr().Is4() || subnet.Bits() != 24 {
		return errors.New("interface ou sous-réseau DHCP du hotspot invalide")
	}
	if err := validateHotspotReservations(c.Entries); err != nil {
		return err
	}
	for _, entry := range c.Entries {
		if hotspotClientIP(entry.IP, subnet) == "" {
			return fmt.Errorf("l’adresse réservée %s doit être une adresse client du sous-réseau %s", entry.IP, subnet.Masked())
		}
	}
	return nil
}

func (c *hotspotDHCPConfig) contents() []byte {
	if c == nil {
		return nil
	}
	// Keep the inactive reservations in a comment when the hotspot is stopped.
	metadata, _ := json.Marshal(c)
	var out bytes.Buffer
	fmt.Fprintf(&out, "%s%s\n", hotspotDHCPHeader, metadata)
	if c.Active {
		for _, entry := range c.Entries {
			// NetworkManager shares this directory between its dnsmasq instances.
			// dnsmasq tags requests with the receiving interface and checks the subnet.
			fmt.Fprintf(&out, "dhcp-host=tag:%s,%s,id:*,%s\n", c.Interface, entry.MAC, entry.IP)
		}
	}
	return out.Bytes()
}

func (m *Manager) readHotspotDHCP() (*hotspotDHCPConfig, error) {
	path := m.path(hotspotDHCPPath)
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil || !info.Mode().IsRegular() || info.Size() > 32<<10 {
		return nil, errors.New("configuration des réservations DHCP inaccessible")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, errors.New("lecture des réservations DHCP impossible")
	}
	line, _, _ := bytes.Cut(data, []byte("\n"))
	metadata, owned := bytes.CutPrefix(line, []byte(hotspotDHCPHeader))
	var config hotspotDHCPConfig
	if !owned || json.Unmarshal(metadata, &config) != nil || config.validate() != nil || !bytes.Equal(data, config.contents()) {
		return nil, errors.New("configuration des réservations DHCP invalide ou modifiée hors de Jeehost")
	}
	return &config, nil
}

func (m *Manager) prepareHotspotDHCP(device, address string, update *HotspotReservationUpdate) (*hotspotDHCPChange, error) {
	before, err := m.readHotspotDHCP()
	if err != nil {
		return nil, err
	}
	if update == nil && (!before.matches(device, address) || before.Active) {
		return nil, nil
	}
	after := &hotspotDHCPConfig{Interface: device, Address: address, Active: true}
	if update != nil {
		after.Entries = update.Entries
	} else {
		after.Entries = before.Entries
	}
	if err := after.validate(); err != nil {
		return nil, err
	}
	if bytes.Equal(before.contents(), after.contents()) {
		return nil, nil
	}
	return &hotspotDHCPChange{Before: before, After: after}, nil
}

func (m *Manager) changeHotspotDHCP(ctx context.Context, change *hotspotDHCPChange, restore bool) error {
	if change == nil {
		return nil
	}
	from, to := change.Before, change.After
	if restore {
		from, to = to, from
	}
	current, err := m.readHotspotDHCP()
	if err != nil {
		return err
	}
	if bytes.Equal(current.contents(), to.contents()) {
		return nil
	}
	if !bytes.Equal(current.contents(), from.contents()) {
		return errors.New("réservations DHCP modifiées hors de Jeehost")
	}
	path := m.path(hotspotDHCPPath)
	if to == nil {
		if err := os.Remove(path); err != nil {
			return err
		}
		dir, err := os.Open(filepath.Dir(path))
		if err != nil {
			return err
		}
		defer dir.Close()
		return dir.Sync()
	}
	if !restore && to.Active && len(to.Entries) > 0 {
		subnet := netip.MustParsePrefix(to.Address)
		leases, err := m.readHotspotLeases(to.Interface, subnet)
		if err != nil {
			return errors.New("lecture des baux DHCP du hotspot impossible")
		}
		leasedTo := make(map[string]string, len(leases))
		for _, lease := range leases {
			leasedTo[lease.IP] = lease.MAC
		}
		for _, entry := range to.Entries {
			if mac := leasedTo[entry.IP]; mac != "" && mac != entry.MAC {
				return fmt.Errorf("l’adresse %s est encore attribuée à un autre client du hotspot", entry.IP)
			}
		}
	}
	if err := atomicfile.Write(path, to.contents(), 0600); err != nil {
		return err
	}
	if !restore && to.Active && len(to.Entries) > 0 {
		if _, err := m.Run(ctx, "dnsmasq", "--test", "--conf-file="+path); err != nil {
			return errors.New("dnsmasq refuse la configuration des réservations DHCP du hotspot")
		}
	}
	return nil
}

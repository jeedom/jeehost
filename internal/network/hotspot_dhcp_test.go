package network

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
)

func TestHotspotDHCPReservationsValidateClientAddresses(t *testing.T) {
	const mac = "02:00:00:00:00:01"
	config := hotspotDHCPConfig{Interface: "wlan0", Address: "10.42.0.1/24", Active: true}
	for _, invalid := range []string{"10.42.0.0", "10.42.0.1", "10.42.0.255", "10.42.1.5", "10.42.0.42\nconf-file=/tmp/test"} {
		config.Entries = []HotspotReservation{{MAC: mac, IP: invalid}}
		if err := config.validate(); err == nil {
			t.Fatalf("accepted invalid hotspot address %q", invalid)
		}
	}
	config.Entries = []HotspotReservation{{MAC: mac, IP: "10.42.0.42"}, {MAC: "02:00:00:00:00:02", IP: "10.42.0.42"}}
	if err := config.validate(); err == nil {
		t.Fatal("duplicate IPv4 accepted")
	}
	config.Entries[1] = HotspotReservation{MAC: mac, IP: "10.42.0.43"}
	if err := config.validate(); err == nil {
		t.Fatal("duplicate MAC accepted")
	}
}

func TestHotspotDHCPReservationRecovery(t *testing.T) {
	m, _ := fixture(t)
	ctx := context.Background()
	const device, address = "wlan0", "10.42.0.1/24"
	const mac, ip = "02:00:00:00:00:01", "10.42.0.42"
	update := &HotspotReservationUpdate{Profile: wifiUUID, Entries: []HotspotReservation{{MAC: mac, IP: ip}}}
	writeFixture(t, m, "/var/lib/NetworkManager/dnsmasq-wlan0.leases", "0 02:00:00:00:00:02 "+ip+" Other-client *\n")
	change, err := m.prepareHotspotDHCP(device, address, update)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.changeHotspotDHCP(ctx, change, false); err == nil || !strings.Contains(err.Error(), "autre client") {
		t.Fatalf("conflicting lease accepted: %v", err)
	}
	if _, err := os.Stat(m.path(hotspotDHCPPath)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("configuration written despite conflicting lease: %v", err)
	}
	writeFixture(t, m, "/var/lib/NetworkManager/dnsmasq-wlan0.leases", "0 "+mac+" "+ip+" This-client *\n")
	m.Run = func(_ context.Context, name string, args ...string) (string, error) {
		if name != "dnsmasq" || strings.Join(args, " ") != "--test --conf-file="+m.path(hotspotDHCPPath) {
			t.Fatalf("unexpected command: %s %v", name, args)
		}
		return "", nil
	}
	if err := m.changeHotspotDHCP(ctx, change, false); err != nil {
		t.Fatal(err)
	}
	config, err := m.readHotspotDHCP()
	if err != nil || config == nil || !strings.Contains(string(config.contents()), "dhcp-host=tag:wlan0,"+mac+",id:*,"+ip+"\n") {
		t.Fatalf("missing DHCP rule for hotspot: %+v %v", config, err)
	}
	inactive := *config
	inactive.Active = false
	stop := &hotspotDHCPChange{Before: config, After: &inactive}
	if err := m.changeHotspotDHCP(ctx, stop, false); err != nil {
		t.Fatal(err)
	}
	stored, err := m.readHotspotDHCP()
	if err != nil || stored == nil || stored.Active || len(stored.Entries) != 1 || strings.Contains(string(stored.contents()), "dhcp-host=") {
		t.Fatalf("stop lost reservations or left DHCP active: %+v %v", stored, err)
	}
	if restart, err := m.prepareHotspotDHCP(device, address, nil); err != nil || restart == nil || !restart.After.Active || len(restart.After.Entries) != 1 {
		t.Fatalf("hotspot restart lost reservations: %+v %v", restart, err)
	}
	if err := m.changeHotspotDHCP(ctx, stop, true); err != nil {
		t.Fatal(err)
	}
	if err := m.changeHotspotDHCP(ctx, change, true); err != nil {
		t.Fatal(err)
	}
	if err := m.changeHotspotDHCP(ctx, change, true); err != nil {
		t.Fatalf("retrying rollback failed: %v", err)
	}
	if _, err := os.Stat(m.path(hotspotDHCPPath)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("rollback left a new DNS configuration behind: %v", err)
	}
}

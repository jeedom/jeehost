package network

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestHotspotClientsJoinOnlyAssociatedStations(t *testing.T) {
	m, _ := fixture(t)
	m.Now = func() time.Time { return time.Unix(2000, 0) }
	writeFixture(t, m, "/var/lib/NetworkManager/dnsmasq-wlan0.leases", "3000 02:00:00:00:00:01 10.42.0.10 Telephone *\n3000 02:00:00:00:00:09 10.42.0.99 Disconnected *\n1999 02:00:00:00:00:02 10.42.0.20 Expired *\n3000 02:00:00:00:00:03 192.168.1.12 Other-network *\n")
	m.Run = func(_ context.Context, name string, args ...string) (string, error) {
		switch name + " " + strings.Join(args, " ") {
		case "iw dev wlan0 station dump":
			return "Station 02:00:00:00:00:04 (on wlan0)\n authorized: no\nStation 02:00:00:00:00:03 (on wlan0)\nStation 02:00:00:00:00:01 (on wlan0)\n authorized: yes\n associated: yes\nStation 02:00:00:00:00:02 (on wlan0)\nStation 02:00:00:00:00:01 (on wlan0)\n", nil
		case "ip -j -4 neigh show dev wlan0":
			return `[{"dst":"10.42.0.21","lladdr":"02:00:00:00:00:02","state":["REACHABLE"]},{"dst":"10.42.0.99","lladdr":"02:00:00:00:00:09","state":["STALE"]},{"dst":"10.42.0.30","lladdr":"02:00:00:00:00:03","state":["FAILED"]},{"dst":"10.42.0.31","lladdr":"02:00:00:00:00:03","dev":"eth0","state":["REACHABLE"]}]`, nil
		default:
			t.Fatalf("unexpected command: %s %v", name, args)
			return "", nil
		}
	}
	got, err := m.hotspotClients(context.Background(), "wlan0", "10.42.0.1/24")
	want := []HotspotClient{{Name: "Telephone", MAC: "02:00:00:00:00:01", IP: "10.42.0.10"}, {MAC: "02:00:00:00:00:02", IP: "10.42.0.21"}, {MAC: "02:00:00:00:00:03"}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatal(got, err)
	}
	// A valid empty station table means zero, even with DHCP leases remaining.
	m.Run = func(context.Context, string, ...string) (string, error) { return "", nil }
	got, err = m.hotspotClients(context.Background(), "wlan0", "10.42.0.1/24")
	if err != nil || got == nil || len(got) != 0 {
		t.Fatal(got, err)
	}
	// Driver/tool failures cannot be reported as zero clients or leak output.
	m.Run = func(context.Context, string, ...string) (string, error) {
		return "private-output", errors.New("private-error")
	}
	if _, err = m.hotspotClients(context.Background(), "wlan0", "10.42.0.1/24"); err == nil || strings.Contains(err.Error(), "private") {
		t.Fatal(err)
	}
}

func TestHotspotClientsMissingLeasesAndCurrentLeasePriority(t *testing.T) {
	m, _ := fixture(t)
	m.Run = func(_ context.Context, name string, args ...string) (string, error) {
		if name == "iw" {
			return "Station 02:00:00:00:00:01 (on wlan0)\n", nil
		}
		return `[{"dst":"10.42.0.42","lladdr":"02:00:00:00:00:01","state":["STALE"]}]`, nil
	}
	got, err := m.hotspotClients(context.Background(), "wlan0", "10.42.0.1/24")
	if err != nil || len(got) != 1 || got[0].IP != "10.42.0.42" || got[0].Name != "" {
		t.Fatal(got, err)
	}
	writeFixture(t, m, "/var/lib/NetworkManager/dnsmasq-wlan0.leases", "0 02:00:00:00:00:01 10.42.0.41 Current-name *\n")
	got, err = m.hotspotClients(context.Background(), "wlan0", "10.42.0.1/24")
	if err != nil || got[0].IP != "10.42.0.41" || got[0].Name != "Current-name" {
		t.Fatal("a stale neighbour must not overwrite a current lease", got, err)
	}
}

func TestHotspotStationsRejectMalformedOrWrongInterface(t *testing.T) {
	for _, raw := range []string{"unexpected output", "Station invalid (on wlan0)", "Station 02:00:00:00:00:01 (on wlan1)", "Station ff:ff:ff:ff:ff:ff (on wlan0)"} {
		if _, err := hotspotStations(raw, "wlan0"); err == nil {
			t.Fatal(raw)
		}
	}
}

func TestHotspotDoesNotReadClientSignal(t *testing.T) {
	m, _ := fixture(t)
	m.Run = func(context.Context, string, ...string) (string, error) {
		t.Fatal("a hotspot has no upstream Wi-Fi link to inspect")
		return "", nil
	}
	zero := 0
	i := m.linkMetrics(context.Background(), Interface{Name: "wlan0", Hotspot: true, Connected: true, Wireless: true, SSID: "Jeehost", Signal: &zero, SignalDBM: &zero, SpeedMbps: 100})
	if i.Signal != nil || i.SignalDBM != nil || i.SpeedMbps != 0 || i.SSID != "Jeehost" {
		t.Fatal(i)
	}
}

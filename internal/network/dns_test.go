package network

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
)

func TestDHCPDNSValidation(t *testing.T) {
	for _, dns := range [][]string{nil, {"192.168.1.1", "1.1.1.1"}} {
		r := Request{Interface: "eth0", Mode: "dhcp", DNS: dns}
		if err := r.Validate(); err != nil {
			t.Fatal(r, err)
		}
	}
	for _, dns := range [][]string{{"bad"}, {"1.1.1.1\nreboot"}, {"127.0.0.1"}, {"2001:4860:4860::8888"}, {"1.1.1.1", "1.1.1.1", "1.1.1.1", "1.1.1.1", "1.1.1.1"}} {
		m, f := fixture(t)
		r := Request{Interface: "eth0", Mode: "dhcp", DNS: dns}
		if _, err := m.Tasks.Run(context.Background(), "network-change", m.Work(r)); err == nil || len(f.calls) != 0 {
			t.Fatal("invalid DNS reached the host", r, err, f.calls)
		}
	}
}

func TestNMDHCPDNSAndAutomaticRestore(t *testing.T) {
	for _, manual := range []bool{false, true} {
		m, f := fixture(t)
		r := Request{Interface: "eth0", Mode: "dhcp"}
		if manual {
			r.DNS = []string{"1.1.1.1", "9.9.9.9"}
		}
		_, apply, err := m.prepare(context.Background(), r)
		if err != nil {
			t.Fatal(err)
		}
		if err = apply(context.Background()); err != nil {
			t.Fatal(err)
		}
		modify := ""
		for _, call := range f.calls {
			if strings.Contains(call, "connection modify") {
				modify = call
			}
		}
		want := "ipv4.dns  ipv4.ignore-auto-dns no"
		if manual {
			want = "ipv4.dns 1.1.1.1,9.9.9.9 ipv4.ignore-auto-dns yes"
		}
		if !strings.Contains(modify, want) || !strings.Contains(modify, "ipv4.method auto") || !strings.Contains(modify, "ipv4.addresses  ipv4.gateway ") || strings.Contains(modify, "ipv6.") {
			t.Fatal("DHCP DNS change altered IP/IPv6 settings or failed to reset DNS", modify)
		}
	}
	// A DNS change uses the same durable rollback as an IP change.
	m, f := fixture(t)
	m.Timeout = 1
	_, err := m.Tasks.Run(context.Background(), "network-change", m.Work(Request{Interface: "eth0", Mode: "dhcp", DNS: []string{"1.1.1.1"}}))
	if err == nil || f.candidate {
		t.Fatal("unconfirmed DNS configuration retained", err, f.candidate)
	}
}

func TestDNSObservationSeparatesConfiguredAndActive(t *testing.T) {
	m, f := fixture(t)
	m.Run = func(ctx context.Context, name string, args ...string) (string, error) {
		s := strings.Join(args, " ")
		switch {
		case strings.Contains(s, "--get-values ipv4.dns "):
			return "9.9.9.9, 1.1.1.1", nil
		case strings.Contains(s, "--mode multiline --fields GENERAL.STATE,"):
			return "GENERAL.STATE:100 (connected)\nGENERAL.CON-UUID:" + oldUUID + "\nIP4.DNS[1]:192.168.1.1\nIP4.DNS[2]:1.1.1.1\nIP6.DNS[1]:2001:4860:4860::8888\nIP6.DNS[2]:--", nil
		}
		return f.run(ctx, name, args...)
	}
	i := m.managed(context.Background(), "eth0")
	if !reflect.DeepEqual(i.DNSConfigured, []string{"9.9.9.9", "1.1.1.1"}) || !reflect.DeepEqual(i.DNS, []string{"192.168.1.1", "1.1.1.1", "2001:4860:4860::8888"}) {
		t.Fatal(i)
	}
	for _, manager := range []string{"systemd-networkd", "ifupdown"} {
		t.Run(manager, func(t *testing.T) {
			m, _ := fixture(t)
			m.Run = func(_ context.Context, name string, args ...string) (string, error) {
				if name == "resolvectl" && strings.Join(args, " ") == "dns eth0" {
					return "Link 2 (eth0): 192.168.1.1 2001:4860:4860::8888", nil
				}
				return "", errors.New("unavailable")
			}
			if manager == "systemd-networkd" {
				writeFixture(t, m, "/sys/class/net/eth0/ifindex", "2")
				writeFixture(t, m, "/run/systemd/netif/links/2", "NETWORK_FILE=/etc/systemd/network/eth0.network\nSETUP_STATE=configured")
				writeFixture(t, m, "/etc/systemd/network/eth0.network", "[Match]\nName=eth0\n[Network]\nDHCP=yes\nDNS=9.9.9.9\n[DHCPv4]\nDNS=8.8.8.8\n")
			} else {
				writeFixture(t, m, "/etc/network/interfaces", "iface eth0 inet dhcp\n    dns-nameservers 9.9.9.9\n")
				writeFixture(t, m, "/run/resolvconf/interface/eth0.dhclient", "search local\nnameserver 192.168.1.1\nnameserver 2001:4860:4860::8888\n")
				writeFixture(t, m, "/run/resolvconf/interface/eth1.dhclient", "nameserver 8.8.8.8\n")
			}
			i := m.managed(context.Background(), "eth0")
			if i.Manager != manager || !reflect.DeepEqual(i.DNSConfigured, []string{"9.9.9.9"}) || !reflect.DeepEqual(i.DNS, []string{"192.168.1.1", "2001:4860:4860::8888"}) {
				t.Fatal(i)
			}
		})
	}
}

func TestNetworkManagerObservationBatchesDeviceReads(t *testing.T) {
	m, f := fixture(t)
	i := m.managed(context.Background(), "eth0")
	if i.Manager != "NetworkManager" || i.Profile != oldUUID || i.Mode != "dhcp" || i.Gateway != "192.168.1.1" {
		t.Fatal(i)
	}
	deviceReads, nmCalls := 0, 0
	for _, call := range f.calls {
		if strings.HasPrefix(call, "nmcli ") {
			nmCalls++
		}
		if strings.Contains(call, "device show eth0") {
			deviceReads++
		}
	}
	if deviceReads != 1 || nmCalls != 3 {
		t.Fatal("repeated NM device queries", f.calls)
	}
	// Empty values, multiple indexed DNS entries and IPv6 colons survive parsing.
	m.Run = func(context.Context, string, ...string) (string, error) {
		return "GENERAL.STATE:30 (disconnected)\nGENERAL.CON-UUID:--\nIP4.GATEWAY:\nIP4.DNS[1]:1.1.1.1\nIP6.DNS[1]:2001:db8::53\nIP6.DNS[2]:fe80::1\nignored line", nil
	}
	v, err := m.nmDevice(context.Background(), "eth0")
	if err != nil || v["GENERAL.CON-UUID"] != "--" || v["IP4.GATEWAY"] != "" || v["IP6.DNS"] != "2001:db8::53\nfe80::1\n" {
		t.Fatal(v, err)
	}
}

func TestNetworkdDNSOverrideAndRestore(t *testing.T) {
	before := "[Match]\nName=eth0\n[Network]\nDHCP=yes\nDNS=192.168.1.1 2001:4860:4860::8888\n[DHCPv4]\nUseDNS=yes\nUseNTP=no\n[DHCPv6]\nUseDNS=no\n"
	after, err := renderNetworkd(before, Request{Interface: "eth0", Mode: "dhcp", DNS: []string{"9.9.9.9"}})
	if err != nil || !strings.Contains(after, "DHCP=yes") || !strings.Contains(after, "DNS=9.9.9.9") || strings.Contains(after, "DNS=192.168.1.1") || !strings.Contains(after, "DNS=2001:4860:4860::8888") || !strings.Contains(after, "[DHCPv4]\nUseDNS=no\nUseNTP=no") || !strings.Contains(after, "[DHCPv6]\nUseDNS=no") {
		t.Fatal(after, err)
	}
	auto, err := renderNetworkd(after, Request{Interface: "eth0", Mode: "dhcp"})
	if err != nil || strings.Contains(auto, "DNS=9.9.9.9") || !strings.Contains(auto, "[DHCPv4]\nUseDNS=yes") || !strings.Contains(auto, "[DHCPv6]\nUseDNS=no") {
		t.Fatal(auto, err)
	}
	// A file without a DHCPv4 section gets one; repeated saves do not accumulate it.
	before = "[Match]\nName=eth0\n[Network]\nDHCP=ipv4\n"
	for range 2 {
		before, err = renderNetworkd(before, Request{Interface: "eth0", Mode: "dhcp", DNS: []string{"1.1.1.1"}})
		if err != nil || strings.Count(before, "[DHCPv4]") != 1 || strings.Count(before, "UseDNS=no") != 1 {
			t.Fatal(before, err)
		}
	}
}

func TestIfupdownDNSPreservesIPv6AndRejectsUnsupportedOverride(t *testing.T) {
	before := "iface eth0 inet static\n    address 192.168.1.10/24\n    gateway 192.168.1.1\n    dns-nameservers 192.168.1.1 2001:4860:4860::8888\n"
	after, err := renderIfup(before, staticRequest())
	if err != nil || !strings.Contains(after, "dns-nameservers 192.168.1.1 1.1.1.1 2001:4860:4860::8888") {
		t.Fatal(after, err)
	}
	if _, err := renderIfup(before, Request{Interface: "eth0", Mode: "dhcp", DNS: []string{"1.1.1.1"}}); err == nil {
		t.Fatal("resolvconf DHCP contribution would silently merge with manual DNS")
	}
}

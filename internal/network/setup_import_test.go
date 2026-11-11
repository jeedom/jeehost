package network

import (
	"context"
	"os"
	"strings"
	"testing"
)

func TestImportIfupStaticDualStackAndKeyfile(t *testing.T) {
	profiles, e := parseIfupImport("auto lo\niface lo inet loopback\nauto eth0\niface eth0 inet static\n address 192.168.1.10\n netmask 255.255.255.0\n gateway 192.168.1.1\n dns-nameservers 192.168.1.1 2001:db8::53\n dns-search lan.example\n metric 123\n mtu 1400\n hwaddress ether 02:11:22:33:44:55\niface eth0 inet6 static\n address 2001:db8::10\n netmask 64\n gateway fe80::1\n")
	if e != nil {
		t.Fatal(e)
	}
	p := *profiles["eth0"]
	p.UUID = oldUUID
	if e = validateImported(p); e != nil {
		t.Fatal(e)
	}
	key := string(importKeyfile(p))
	for _, want := range []string{"[ipv4]\nmethod=manual", "[ipv6]\nmethod=manual", "address1=192.168.1.10/24", "address1=2001:db8::10/64", "gateway=fe80::1", "dns=2001:db8::53;", "dns-search=lan.example;", "route-metric=123", "mtu=1400", "cloned-mac-address=02:11:22:33:44:55"} {
		if !strings.Contains(key, want) {
			t.Fatal(want, key)
		}
	}
}
func TestImportNetworkdPreservesDHCPStaticIPv6AndDNSPolicy(t *testing.T) {
	p, e := parseNetworkdImport("[Match]\nName=eth*\n[Network]\nDHCP=ipv4\nAddress=2001:db8::10/64\nGateway=fe80::1\nDNS=9.9.9.9 2001:db8::53\nDomains=lan.example\nIPv6AcceptRA=no\n[Link]\nMTUBytes=1450\n[DHCPv4]\nUseDNS=no\nRouteMetric=42\n", "eth0")
	if e != nil {
		t.Fatal(e)
	}
	p.UUID = oldUUID
	if e = validateImported(p); e != nil {
		t.Fatal(e)
	}
	key := string(importKeyfile(p))
	for _, want := range []string{"[ipv4]\nmethod=auto", "[ipv6]\nmethod=manual", "address1=2001:db8::10/64", "ignore-auto-dns=true", "route-metric=42", "dhcp-client-id=mac"} {
		if !strings.Contains(key, want) {
			t.Fatal(want, key)
		}
	}
	for _, text := range []string{"[Match]\nName=eth0\n[Network]\nDHCP=yes\n[Route]\nDestination=10.0.0.0/8", "[Match]\nName=eno*\n[Network]\nDHCP=yes", "[Match]\nName=eth0\n[Network]\nDHCP=yes\nBridge=br0", "[Match]\nName=eth0\n[Network]\nDHCP=no\nDNS=1.1.1.1"} {
		p, e = parseNetworkdImport(text, "eth0")
		if e == nil && validateImported(p) == nil {
			t.Fatal("unsafe import", text)
		}
	}
}
func TestNetworkSetupReportsUnsupportedNetworkdMatch(t *testing.T) {
	m, _ := setupFixture(t, false)
	if err := os.Remove(m.path("/etc/network/interfaces")); err != nil {
		t.Fatal(err)
	}
	const path = "/etc/systemd/network/10-eth.network"
	writeFixture(t, m, "/sys/class/net/eth0/ifindex", "2")
	writeFixture(t, m, "/run/systemd/netif/links/2", "NETWORK_FILE="+path+"\nSETUP_STATE=configured\n")
	writeFixture(t, m, path, "[Match]\nMACAddress=02:11:22:33:44:55\n[Network]\nDHCP=yes\n")

	report := m.SetupStatus(context.Background())
	if report.Ready || report.CanInstall {
		t.Fatalf("unsafe networkd migration allowed: %+v", report)
	}
	for _, want := range []string{"eth0", path, "MACAddress=", "[Match]", "Name=", "La configuration réseau actuelle est conservée."} {
		if !strings.Contains(report.Reason, want) {
			t.Errorf("migration message missing %q: %q", want, report.Reason)
		}
	}
	if strings.Contains(report.Reason, "02:11:22:33:44:55") {
		t.Errorf("migration message contains the match value: %q", report.Reason)
	}
}
func TestNetworkSetupImportsNetworkdStaticAddressesAndRefusesChangedSource(t *testing.T) {
	m, f := setupFixture(t, false)
	_ = os.Remove(m.path("/etc/network/interfaces"))
	writeFixture(t, m, "/sys/class/net/eth0/ifindex", "2")
	writeFixture(t, m, "/run/systemd/netif/links/2", "NETWORK_FILE=/etc/systemd/network/10-eth.network\nSETUP_STATE=configured\n")
	source := "[Match]\nName=eth0\n[Network]\nAddress=192.168.1.10/24\nGateway=192.168.1.1\nDNS=192.168.1.1\n"
	writeFixture(t, m, "/etc/systemd/network/10-eth.network", source)
	f.aptFail = true
	if _, e := m.Tasks.Run(context.Background(), "install", m.InstallNetworkManagerWork()); e == nil {
		t.Fatal("failure ignored")
	}
	s := setupStateAt(t, m, "preparing")
	if len(s.Profiles) != 1 || s.Profiles[0].IPv4.Method != "manual" {
		t.Fatal(s)
	}
	writeFixture(t, m, "/etc/systemd/network/10-eth.network", source+"# edited\n")
	f.aptFail = false
	if _, e := m.Tasks.Run(context.Background(), "install", m.InstallNetworkManagerWork()); e == nil || !strings.Contains(e.Error(), "source modifiée") {
		t.Fatal(e)
	}
	if im, _ := m.fileImage("/etc/systemd/system/networking.service"); im.Kind != "absent" {
		t.Fatal("old manager masked after source changed", im)
	}
	setupRun(t, m, false)
	if got := m.read("/etc/systemd/network/10-eth.network"); !strings.Contains(got, "# edited") {
		t.Fatal(got)
	}
}
func TestFirstEthernetProfileUsesNormalRollback(t *testing.T) {
	m, _ := fixture(t)
	m.Run = func(_ context.Context, n string, a ...string) (string, error) {
		s := strings.Join(a, " ")
		switch {
		case strings.Contains(s, "--mode multiline"):
			return "GENERAL.STATE:30 (disconnected)\nGENERAL.CON-UUID:--", nil
		case strings.Contains(s, "--get-values GENERAL.STATE"):
			return "30 (disconnected)", nil
		}
		return "", nil
	}
	p, apply, e := m.prepare(context.Background(), staticRequest())
	if e != nil {
		t.Fatal(e)
	}
	if p.OldProfile != "" || p.NewFile == "" {
		t.Fatal(p)
	}
	if e = apply(context.Background()); e != nil {
		t.Fatal(e)
	}
	if got := m.read(p.NewFile); !strings.Contains(got, "id="+p.Candidate) || !strings.Contains(got, "address1=192.168.1.20/24") {
		t.Fatal(got)
	}
	if e = m.undo(context.Background(), p); e != nil {
		t.Fatal(e)
	}
	if _, e = os.Stat(m.path(p.NewFile)); !os.IsNotExist(e) {
		t.Fatal("candidate retained", e)
	}
}

func TestNetworkSetupSourceSetCannotDriftDuringAPT(t *testing.T) {
	m, f := setupFixture(t, false)
	writeFixture(t, m, "/etc/network/interfaces", "source /etc/network/interfaces.d/*\nauto eth0\niface eth0 inet dhcp\n")
	f.aptFail = true
	if _, e := m.Tasks.Run(context.Background(), "install", m.InstallNetworkManagerWork()); e == nil {
		t.Fatal("failure ignored")
	}
	writeFixture(t, m, "/etc/network/interfaces.d/new", "iface eth1 inet static\n address 10.0.0.2/24\n")
	f.aptFail = false
	if _, e := m.Tasks.Run(context.Background(), "install", m.InstallNetworkManagerWork()); e == nil || !strings.Contains(e.Error(), "sources ifupdown modifiée") {
		t.Fatal(e)
	}
	if im, _ := m.fileImage("/etc/systemd/system/networking.service"); im.Kind != "absent" {
		t.Fatal("masked after source set changed", im)
	}
	setupRun(t, m, false)
	// Parent traversals are rejected before an invalid recovery state is written.
	writeFixture(t, m, "/etc/network/interfaces", "source /etc/network/../outside\n")
	writeFixture(t, m, "/etc/outside", "iface eth0 inet dhcp\n")
	if _, e := m.ifupFiles(); e == nil {
		t.Fatal("external source accepted")
	}
}

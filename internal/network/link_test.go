package network

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestLinkSpeedAndConnectionState(t *testing.T) {
	m, f := fixture(t)
	writeFixture(t, m, "/sys/class/net/eth0/carrier", "1")
	writeFixture(t, m, "/sys/class/net/eth0/speed", "1000")
	i := m.managed(context.Background(), "eth0")
	if !i.Connected || i.SpeedMbps != 1000 {
		t.Fatal(i)
	}
	// Administrative UP or carrier alone must not override NM's disconnected state.
	m.Run = func(ctx context.Context, name string, args ...string) (string, error) {
		if strings.Contains(strings.Join(args, " "), "GENERAL.STATE") {
			return "GENERAL.STATE:30 (disconnected)", nil
		}
		return f.run(ctx, name, args...)
	}
	i = m.managed(context.Background(), "eth0")
	if i.Connected || i.SpeedMbps != 0 {
		t.Fatal("disconnected interface advertised as connected", i)
	}
	// Observation still works for ifupdown/networkd or unmanaged NICs without nmcli.
	m.Run = func(context.Context, string, ...string) (string, error) { return "", errors.New("not installed") }
	i = m.managed(context.Background(), "eth0")
	if !i.Connected || i.SpeedMbps != 1000 {
		t.Fatal(i)
	}
	for _, bad := range []string{"", "-1", "0", "NaN", "Inf", "4294967295"} {
		writeFixture(t, m, "/sys/class/net/eth0/speed", bad)
		i = m.managed(context.Background(), "eth0")
		if i.SpeedMbps != 0 {
			t.Fatal("invalid driver speed accepted", bad, i.SpeedMbps)
		}
	}
	writeFixture(t, m, "/sys/class/net/eth0/carrier", "0")
	i = m.managed(context.Background(), "eth0")
	if i.Connected {
		t.Fatal("carrier down advertised as connected", i)
	}
}
func TestWirelessLinkMetricsAndOptionalTool(t *testing.T) {
	output := "Connected to 11:22:33:44:55:66 (on wlan0)\n\tSSID: Maison <script>\n\tsignal: -47 dBm\n\ttx bitrate: 72.2 MBit/s MCS 7 short GI\n\trx bitrate: 65.0 MBit/s MCS 7\n"
	i := Interface{Name: "wlan0", Wireless: true, Connected: true}
	readWirelessLink(output, &i)
	if i.SSID != "Maison <script>" || i.SignalDBM == nil || *i.SignalDBM != -47 || i.SpeedMbps != 72.2 || i.RxMbps != 65 {
		t.Fatal(i)
	}
	m, _ := fixture(t)
	calls := 0
	m.Run = func(_ context.Context, name string, args ...string) (string, error) {
		calls++
		if name != "iw" || strings.Join(args, " ") != "dev wlan0 link" {
			t.Fatal(name, args)
		}
		return output, nil
	}
	i = m.linkMetrics(context.Background(), Interface{Name: "wlan0", Wireless: true, Connected: true})
	if i.SpeedMbps != 72.2 {
		t.Fatal(i)
	}
	m.Run = func(context.Context, string, ...string) (string, error) { return "", errors.New("iw missing") }
	zero := 0
	i = m.linkMetrics(context.Background(), Interface{Name: "wlan0", Wireless: true, Connected: true, SSID: "Configured name", Signal: &zero})
	if i.SSID != "Configured name" || i.Signal == nil || *i.Signal != 0 || i.SignalDBM != nil || i.SpeedMbps != 0 {
		t.Fatal("missing iw erased NM observation or fabricated metrics", i)
	}
	m.Run = func(context.Context, string, ...string) (string, error) {
		t.Fatal("queried a disconnected radio")
		return "", nil
	}
	i = m.linkMetrics(context.Background(), Interface{Name: "wlan0", Wireless: true, SSID: "stale", Signal: &zero})
	if i.SSID != "" || i.Signal != nil || calls != 1 {
		t.Fatal(i, calls)
	}
	for input, want := range map[string]float64{"2.4 Gbit/s HE-MCS 11": 2400, "500 kbit/s": 0.5, "-1 MBit/s": 0, "NaN MBit/s": 0, "Inf MBit/s": 0, "0 MBit/s": 0, "200 MB/s": 0, "invalid": 0} {
		if got := bitrateMbps(input); got != want {
			t.Fatal(input, got, want)
		}
	}
	invalid := Interface{}
	readWirelessLink("signal: -200 dBm\nsignal: NaN dBm\n", &invalid)
	if invalid.SignalDBM != nil {
		t.Fatal(invalid)
	}
}
func TestWiFiZeroPercentIsKnown(t *testing.T) {
	m, f := fixture(t)
	m.Run = func(ctx context.Context, name string, args ...string) (string, error) {
		s := strings.Join(args, " ")
		if strings.Contains(s, "802-11-wireless.ssid") {
			return profileReply(args[8], map[string]string{"ipv4.method": "auto", "802-11-wireless.mode": "infrastructure", "802-11-wireless.ssid": "Maison"}), nil
		}
		if strings.Contains(s, "IN-USE,SIGNAL") {
			return "*:0", nil
		}
		if name == "iw" {
			return "", errors.New("unsupported")
		}
		return f.run(ctx, name, args...)
	}
	writeFixture(t, m, "/sys/class/net/eth0/wireless/marker", "")
	i := m.managed(context.Background(), "eth0")
	if !i.Connected || i.Signal == nil || *i.Signal != 0 || i.SSID != "Maison" || i.Reason != "" {
		t.Fatal(i)
	}
}

func TestLocalUplinkFollowsCarrierWiFiAndPPP(t *testing.T) {
	m, _ := fixture(t)
	m.Addresses = func(string) ([]string, error) { return []string{"2001:db8::1/64"}, nil }
	check := func(want bool) {
		t.Helper()
		got, err := m.LocalUplink(context.Background())
		if err != nil || got != want {
			t.Fatalf("uplink %v, %v (want %v)", got, err, want)
		}
	}
	writeFixture(t, m, "/sys/class/net/docker0/carrier", "1")
	check(false)
	writeFixture(t, m, "/sys/class/net/eth0/carrier", "1")
	check(true)
	writeFixture(t, m, "/sys/class/net/eth0/carrier", "0")
	writeFixture(t, m, "/sys/class/net/wlan0/device/present", "1")
	writeFixture(t, m, "/sys/class/net/wlan0/wireless/present", "1")
	writeFixture(t, m, "/sys/class/net/wlan0/carrier", "1")
	m.Run = func(context.Context, string, ...string) (string, error) {
		return "Connected to 00:11:22:33:44:55 (on wlan0)", nil
	}
	check(true)
	m.Run = func(context.Context, string, ...string) (string, error) { return "Not connected.", nil }
	check(false)
	writeFixture(t, m, "/sys/class/net/ppp0/type", "512")
	writeFixture(t, m, "/sys/class/net/ppp0/carrier", "1")
	check(true)
	m.Addresses = func(string) ([]string, error) { return []string{"fe80::1/64"}, nil }
	check(false)
}

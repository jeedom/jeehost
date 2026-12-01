package network

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

func TestEthernetWifiPriorityFailureRecoveryAndReconnect(t *testing.T) {
	m, _ := fixture(t)
	for _, dir := range []string{"/sys/class/net/wlan0/device", "/sys/class/net/wlan0/wireless", "/proc/sys/net/ipv4/conf/all", "/proc/sys/net/ipv4/conf/eth0", "/proc/sys/net/ipv4/conf/wlan0"} {
		if err := os.MkdirAll(m.path(dir), 0700); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"all", "eth0", "wlan0"} {
		writeFixture(t, m, "/proc/sys/net/ipv4/conf/"+name+"/rp_filter", "2")
	}
	online := map[string]bool{"eth0": true, "wlan0": true}
	disconnected := map[string]bool{}
	wifiMode := "infrastructure"
	metrics := map[string]int{"eth0": 100, "wlan0": 600}
	priorities := map[string]uplinkPriorities{"eth0": {100, 100, 100, 100}, "wlan0": {600, 600, 600, 600}}
	now := time.Now()
	m.Now = func() time.Time { return now }
	m.Probe = func(_ context.Context, name string, dns []string) bool {
		if len(dns) != 1 || dns[0] != "192.168.1.1" {
			t.Error("interface DNS lost", name, dns)
		}
		return online[name]
	}
	calls := []string{}
	m.Run = func(_ context.Context, name string, args ...string) (string, error) {
		line := strings.Join(args, " ")
		calls = append(calls, name+" "+line)
		if name == "busctl" {
			nic, uuid := "eth0", oldUUID
			if strings.Contains(line, "/Devices/2 ") {
				nic, uuid = "wlan0", "22222222-2222-4222-8222-222222222222"
			}
			return appliedPriorityReply(uuid, priorities[nic]), nil
		}
		nic := args[len(args)-1]
		if name == "ip" {
			return fmt.Sprintf(`[{"metric":%d}]`, metrics[nic]), nil
		}
		if strings.Contains(line, "GENERAL.STATE") {
			if disconnected[nic] {
				return "GENERAL.STATE:30 (disconnected)\nGENERAL.TYPE:ethernet", nil
			}
			kind, id, path := "ethernet", oldUUID, "/org/freedesktop/NetworkManager/Devices/1"
			if nic == "wlan0" {
				kind = "wifi"
				id = "22222222-2222-4222-8222-222222222222"
				path = "/org/freedesktop/NetworkManager/Devices/2"
			}
			return "GENERAL.STATE:100 (connected)\nGENERAL.TYPE:" + kind + "\nGENERAL.CON-UUID:" + id + "\nGENERAL.DBUS-PATH:" + path + "\nIP4.DNS[1]:192.168.1.1", nil
		}
		if strings.Contains(line, "--fields ipv4.method,") {
			return profileReply(args[8], map[string]string{"ipv4.method": "auto", "802-11-wireless.mode": wifiMode}), nil
		}
		if strings.Contains(line, "device modify") {
			for i, v := range args {
				if v == "modify" {
					var metric int
					fmt.Sscan(args[i+3], &metric)
					metrics[args[i+1]] = metric
					priorities[args[i+1]] = uplinkPriorities{int64(metric), int64(metric), int64(metric), int64(metric)}
					break
				}
			}
			return "", nil
		}
		if strings.Contains(line, "--get-values") {
			return "", nil
		}
		t.Fatal("unexpected command", name, line)
		return "", nil
	}
	tick := func() {
		t.Helper()
		m.TickUplinks(context.Background())
		m.Tasks.Wait()
		if r := m.PriorityStatus(); r.Error != "" {
			t.Fatal(r)
		}
	}
	tick()
	if m.PriorityStatus().Selected != "eth0" {
		t.Fatal(m.PriorityStatus())
	}
	if history, err := m.Tasks.List(); err != nil || len(history) != 0 {
		t.Fatal("correct priorities created a startup activity", history, err)
	}
	disconnected["eth0"], wifiMode = true, "ap"
	if primary, err := m.PrimaryRoute(context.Background()); err != nil || primary {
		t.Fatal("a hotspot is not a primary route", primary, err)
	}
	wifiMode = "infrastructure"
	if primary, err := m.PrimaryRoute(context.Background()); err != nil || !primary {
		t.Fatal("a client Wi-Fi route should be detected", primary, err)
	}
	disconnected["eth0"] = false
	before := len(calls)
	tick()
	for _, call := range calls[before:] {
		if strings.Contains(call, "device modify") {
			t.Fatal("steady state was rewritten", call)
		}
	}
	online["eth0"] = false
	tick()
	tick()
	if metrics["eth0"] != 100 {
		t.Fatal("failed too early", metrics)
	}
	tick()
	if metrics["eth0"] != 20100 || metrics["wlan0"] != 600 || m.PriorityStatus().Selected != "wlan0" {
		t.Fatal(metrics, m.PriorityStatus())
	}
	if ok, err := m.PrimaryInternet(context.Background()); !ok || err != nil {
		t.Fatal("Wi-Fi must prevent cellular failover", ok, err)
	}
	online["eth0"] = true
	now = now.Add(20 * time.Second)
	tick()
	now = now.Add(100 * time.Second)
	tick()
	if metrics["eth0"] != 20100 {
		t.Fatal("returned too early")
	}
	now = now.Add(20 * time.Second)
	tick()
	if metrics["eth0"] != 100 || m.PriorityStatus().Selected != "eth0" {
		t.Fatal("stable Ethernet did not regain priority")
	}
	metrics["eth0"] = 500 // NM reconnection restores the saved, unmodified profile.
	tick()
	if metrics["eth0"] != 100 {
		t.Fatal("reconnected profile did not regain priority")
	}
	now = now.Add(2 * time.Minute)
	if _, err := m.PrimaryInternet(context.Background()); err == nil {
		t.Fatal("stale successful tests accepted")
	}
	for _, call := range calls {
		if strings.Contains(call, "connection modify") || strings.Contains(call, "disconnect") {
			t.Fatal("saved profile or LAN modified", call)
		}
	}

	online["eth0"] = false
	for range 3 {
		tick()
	}
	if metrics["eth0"] != 20100 {
		t.Fatal("expected Ethernet penalty before switching to local mode", metrics)
	}
	probe := m.Probe
	m.Probe = func(context.Context, string, []string) bool {
		t.Error("Internet probe ran in local mode")
		return false
	}
	writeFixture(t, m, "/proc/sys/net/ipv4/conf/all/rp_filter", "1")
	writeFixture(t, m, "/proc/sys/net/ipv4/conf/eth0/rp_filter", "1")
	if err := m.SetInternetCheck(false); err != nil {
		t.Fatal(err)
	}
	tick()
	if r := New(m.Tasks).PriorityStatus(); !r.ChecksDisabled || r.Online {
		t.Fatal("local mode did not survive restart", r)
	}
	if r := m.PriorityStatus(); !r.ChecksDisabled || r.Online || r.Selected != "eth0" || metrics["eth0"] != 100 {
		t.Fatal("local mode did not restore Ethernet priority", r, metrics)
	}
	m.Probe = probe
	writeFixture(t, m, "/proc/sys/net/ipv4/conf/all/rp_filter", "2")
	writeFixture(t, m, "/proc/sys/net/ipv4/conf/eth0/rp_filter", "2")
	if err := m.SetInternetCheck(true); err != nil {
		t.Fatal(err)
	}
	tick()
	if r := m.PriorityStatus(); r.ChecksDisabled || !r.Online || metrics["eth0"] != 100 {
		t.Fatal("expected fresh checks and a fresh failure count", r, metrics)
	}
}

func TestPriorityInventoryFailureDoesNotDeclareAllUplinksOffline(t *testing.T) {
	m, _ := fixture(t)
	m.Run = func(context.Context, string, ...string) (string, error) {
		return "", fmt.Errorf("NetworkManager unavailable")
	}
	m.TickUplinks(context.Background())
	if _, err := m.PrimaryInternet(context.Background()); err == nil {
		t.Fatal("incomplete inventory would promote 4G")
	}
}

func TestPriorityRevalidatesBeforeWritingAndSurfacesFailures(t *testing.T) {
	for _, scenario := range []string{"changed-routing", "reconnected", "write-failure", "metric-zero"} {
		t.Run(scenario, func(t *testing.T) {
			m, _ := fixture(t)
			for _, name := range []string{"all", "eth0"} {
				writeFixture(t, m, "/proc/sys/net/ipv4/conf/"+name+"/rp_filter", "2")
			}
			changed, writes := false, 0
			m.Probe = func(context.Context, string, []string) bool { return true }
			m.BeforeChange = func(context.Context) error { changed = true; return nil }
			m.Run = func(_ context.Context, name string, args ...string) (string, error) {
				line := strings.Join(args, " ")
				switch {
				case name == "busctl":
					return appliedPriorityReply(oldUUID, uplinkPriorities{100, 100, 0, 0}), nil
				case name == "ip":
					if scenario == "metric-zero" {
						return `[{"metric":0}]`, nil
					}
					return `[{"metric":100}]`, nil
				case strings.Contains(line, "device show eth0"):
					generation := "/active/1"
					if changed && scenario == "reconnected" {
						generation = "/active/2"
					}
					return "GENERAL.STATE:100 (connected)\nGENERAL.TYPE:ethernet\nGENERAL.CON-UUID:" + oldUUID + "\nGENERAL.CON-PATH:" + generation + "\nGENERAL.DBUS-PATH:/org/freedesktop/NetworkManager/Devices/1", nil
				case strings.Contains(line, "--fields ipv4.method,"):
					v := map[string]string{"ipv4.method": "auto"}
					if changed && scenario == "changed-routing" {
						v["ipv4.routing-rules"] = "priority 5 from all table 42"
					}
					return profileReply(args[8], v), nil
				case strings.Contains(line, "device modify"):
					writes++
					if scenario == "write-failure" {
						return "", fmt.Errorf("write failed")
					}
					return "", nil
				default:
					t.Fatal(name, args)
					return "", nil
				}
			}
			m.TickUplinks(context.Background())
			m.Tasks.Wait()
			r := m.PriorityStatus()
			if scenario == "metric-zero" {
				if writes != 1 || r.Error != "" {
					t.Fatal(writes, r)
				}
			} else {
				if r.Error == "" {
					t.Fatal("failed mutation was hidden", r)
				}
				if scenario != "write-failure" && writes != 0 {
					t.Fatal("stale connection was modified", writes)
				}
			}
		})
	}
}

func TestPriorityRejectsFutureSuccessfulProbe(t *testing.T) {
	m, _ := fixture(t)
	m.priority = PriorityReport{Online: true, CheckedAt: time.Now().Add(time.Hour)}
	if _, err := m.PrimaryInternet(context.Background()); err == nil {
		t.Fatal("future probe accepted after clock rollback")
	}
}

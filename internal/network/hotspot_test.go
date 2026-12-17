package network

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const wifiUUID = "22222222-2222-4222-8222-222222222222"

func hotspotFixture(t *testing.T) (*Manager, *[]string, *bool, *bool) {
	t.Helper()
	m, _ := fixture(t)
	m.HotspotReadyTimeout = 10 * time.Millisecond
	for _, part := range []string{"device", "wireless"} {
		if err := os.MkdirAll(m.path("/sys/class/net/wlan0/"+part), 0700); err != nil {
			t.Fatal(err)
		}
	}
	calls := []string{}
	supported, client := true, false
	activeID, candidate, address := "", "", ""
	m.Run = func(_ context.Context, n string, a ...string) (string, error) {
		line := n + " " + strings.Join(a, " ")
		calls = append(calls, line)
		switch {
		case n == "wpa_supplicant" && strings.Join(a, " ") == "-v":
			return "wpa_supplicant v2.10\nCopyright", nil
		case strings.Contains(line, "connection load"):
			b, err := os.ReadFile(a[len(a)-1])
			if err != nil {
				return "", err
			}
			for _, row := range strings.Split(string(b), "\n") {
				if value, ok := strings.CutPrefix(row, "uuid="); ok {
					candidate = value
				}
				if value, ok := strings.CutPrefix(row, "address1="); ok {
					address = value
				}
			}
			return "", nil
		case strings.Contains(line, "connection up uuid"):
			activeID = a[8]
			return "", nil
		case strings.Contains(line, "connection down"), strings.Contains(line, "device disconnect"):
			activeID = ""
			return "", nil
		case strings.Contains(line, "--get-values NAME connection show"):
			if candidate != "" {
				return "jeehost-" + candidate, nil
			}
			return "", nil
		case strings.Contains(line, "--fields 802-11-wireless.mode,"):
			return profileReply(a[8], map[string]string{"802-11-wireless.mode": "infrastructure"}), nil
		case n == "iptables":
			return "", errors.New("Docker user chain absent")
		case n == "dnsmasq" || n == "nft":
			return "version", nil
		case n == "ip":
			return `[{"dst":"default"},{"dst":"10.42.0.0/24"},{"dst":"172.17.0.0/16"}]`, nil
		case strings.Contains(line, "WIFI-PROPERTIES.AP"):
			value := "no"
			if supported {
				value = "yes"
			}
			return "GENERAL.STATE:100 (connected)\nWIFI-PROPERTIES.AP:" + value + "\nWIFI-PROPERTIES.WPA2:yes", nil
		case strings.Contains(line, "UUID,TYPE,AUTOCONNECT,DEVICE,FILENAME"):
			if client {
				return wifiUUID + ":802-11-wireless:yes:--:/etc/NetworkManager/system-connections/home.nmconnection", nil
			}
			return "", nil
		case strings.Contains(line, "GENERAL.STATE"):
			if activeID != "" {
				return "GENERAL.STATE:100 (connected)\nGENERAL.CON-UUID:" + activeID + "\nGENERAL.TYPE:wifi\nIP4.ADDRESS[1]:" + address, nil
			}
			return "GENERAL.STATE:30 (disconnected)\nGENERAL.TYPE:wifi", nil
		case strings.Contains(line, "802-11-wireless.mode"):
			return "infrastructure", nil
		case strings.Contains(line, "radio wifi"):
			return "enabled", nil
		case strings.Contains(line, "connection.autoconnect"):
			return "yes", nil
		case strings.Contains(line, "connection load"), strings.Contains(line, "connection up"), strings.Contains(line, "connection modify"), strings.Contains(line, "connection down"):
			return "", nil
		}
		return "", nil
	}
	return m, &calls, &supported, &client
}

func TestHotspotRejectsUnsupportedHardwareSavedClientAndMissingPackages(t *testing.T) {
	for _, scenario := range []string{"unsupported", "client", "dependencies"} {
		t.Run(scenario, func(t *testing.T) {
			m, calls, supported, client := hotspotFixture(t)
			if scenario == "unsupported" {
				*supported = false
			}
			if scenario == "client" {
				*client = true
			}
			if scenario == "dependencies" {
				run := m.Run
				m.Run = func(ctx context.Context, n string, a ...string) (string, error) {
					if n == "dnsmasq" {
						return "", errors.New("absent")
					}
					return run(ctx, n, a...)
				}
			}
			r := Request{Interface: "wlan0", Action: "hotspot", SSID: "Jeehost", Password: "secret-pass"}
			if err := r.Validate(); err != nil {
				t.Fatal(err)
			}
			if _, _, err := m.prepare(context.Background(), r); err == nil {
				t.Fatal("invalid hotspot allowed")
			}
			for _, line := range *calls {
				if strings.Contains(line, "connection load") || strings.Contains(line, "connection modify") {
					t.Fatal("host mutated during validation", line)
				}
			}
		})
	}
}

func TestHotspotProfileUsesSharedWPA2NonConflictingSubnetAndNoSecretArguments(t *testing.T) {
	m, calls, _, _ := hotspotFixture(t)
	r := Request{Interface: "wlan0", Action: "hotspot", SSID: "Jeehost : maison", Password: "private-secret"}
	if err := r.Validate(); err != nil {
		t.Fatal(err)
	}
	p, apply, err := m.prepare(context.Background(), r)
	if err != nil {
		t.Fatal(err)
	}
	if p.ExpectedIP != "10.42.1.1" {
		t.Fatal("subnet conflict", p.ExpectedIP)
	}
	// Real Work saves the undo before calling apply; test that exact sequence.
	if err := m.save(p); err != nil {
		t.Fatal(err)
	}
	if err := apply(context.Background()); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(m.path(p.NewFile))
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{"mode=ap", "band=bg", "channel=6", "powersave=2", "pmf=1", "method=shared", "address1=10.42.1.1/24", "method=disabled", "proto=rsn", "psk=private-secret", "autoconnect=true"} {
		if !strings.Contains(string(b), value) {
			t.Fatal("missing setting", value, string(b))
		}
	}
	info, _ := os.Stat(m.path(p.NewFile))
	if info.Mode().Perm() != 0600 {
		t.Fatal("hotspot keyfile exposed")
	}
	if strings.Contains(strings.Join(*calls, "\n"), r.Password) {
		t.Fatal("secret in argv")
	}
	if loaded, err := m.load(); err != nil || loaded.ID != p.ID {
		t.Fatal("hotspot cannot be recovered", loaded, err)
	}
}

func TestDisableSavedWifiPreservesProfilesAndCanRollback(t *testing.T) {
	m, calls, _, client := hotspotFixture(t)
	*client = true
	p, apply, err := m.prepare(context.Background(), Request{Interface: "wlan0", Action: "wifi-disable"})
	if err != nil {
		t.Fatal(err)
	}
	if len(p.WifiProfiles) != 1 || !p.WifiProfiles[0].Autoconnect {
		t.Fatal(p)
	}
	if err := m.save(p); err != nil {
		t.Fatal(err)
	}
	if err := apply(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := m.undo(context.Background(), p); err != nil {
		t.Fatal(err)
	}
	all := strings.Join(*calls, "\n")
	if !strings.Contains(all, "connection.autoconnect no") || !strings.Contains(all, "connection.autoconnect yes") || strings.Contains(all, "connection delete") {
		t.Fatal("saved client profile lost", all)
	}
}

func TestHotspotRejectsOpenOrWeakKey(t *testing.T) {
	for _, security := range []string{"open", "invalid"} {
		r := Request{Interface: "wlan0", Action: "hotspot", SSID: "Jeehost", Security: security, Password: "safe-password"}
		if r.Validate() == nil {
			t.Fatal("unsupported security allowed", security)
		}
	}
	r := Request{Interface: "wlan0", Action: "hotspot", SSID: "Jeehost", Password: "tiny"}
	if r.Validate() == nil {
		t.Fatal("weak key allowed")
	}
}

func TestDockerHotspotRulesAreScopedIdempotentAndRemovable(t *testing.T) {
	m, _ := fixture(t)
	rules := map[string]bool{}
	chains := map[string]bool{"DOCKER-USER": true}
	calls := []string{}
	m.Run = func(_ context.Context, n string, a ...string) (string, error) {
		calls = append(calls, n+" "+strings.Join(a, " "))
		if n != "iptables" {
			t.Fatal(n)
		}
		action := a[2]
		if strings.Contains(strings.Join(a, " "), "-m comment") || strings.Contains(strings.Join(a, " "), "-m conntrack") {
			t.Fatal("optional kernel module required", a)
		}
		if action == "-S" {
			if !chains[a[3]] {
				return "", errors.New("absent")
			}
			return "", nil
		}
		key := strings.Join(a[3:], " ")
		switch action {
		case "-C":
			if !rules[key] {
				return "", errors.New("absent")
			}
		case "-I", "-A":
			rules[key] = true
		case "-N":
			chains[a[3]] = true
		case "-X":
			delete(chains, a[3])
		case "-D":
			delete(rules, key)
		default:
			t.Fatal(action)
		}
		return "", nil
	}
	if err := m.hotspotForwarding(context.Background(), "wlan0", "10.42.1.1/24", wifiUUID, true); err != nil {
		t.Fatal(err)
	}
	if ready, err := m.hotspotFirewallReady(context.Background(), "wlan0", "10.42.1.1/24", wifiUUID); !ready || err != nil {
		t.Fatal(ready, err)
	}
	before := len(calls)
	_ = m.hotspotForwarding(context.Background(), "wlan0", "10.42.1.1/24", wifiUUID, true)
	for _, call := range calls[before:] {
		if strings.Contains(call, " -I ") {
			t.Fatal("duplicate firewall rule")
		}
	}
	if err := m.hotspotForwarding(context.Background(), "wlan0", "10.42.1.1/24", wifiUUID, false); err != nil || len(rules) != 0 {
		t.Fatal(rules, err)
	}
	for _, call := range calls {
		if strings.Contains(call, " -P ") || strings.Contains(call, " -F ") || (!strings.Contains(call, "DOCKER-USER") && !strings.Contains(call, "JEEHOST-HS-")) {
			t.Fatal("global firewall mutation", call)
		}
	}
}

func TestHotspotUpdateConfirmsFromEthernetOrRollsBack(t *testing.T) {
	for _, confirm := range []bool{false, true} {
		t.Run(fmt.Sprint(confirm), func(t *testing.T) {
			m, calls := existingHotspotFixture(t)
			m.Timeout = time.Second
			if !confirm {
				m.Timeout = 20 * time.Millisecond
			}
			run := m.Run
			candidate := ""
			m.Run = func(ctx context.Context, n string, a ...string) (string, error) {
				line := strings.Join(a, " ")
				if strings.Contains(line, "connection load") {
					candidate = strings.TrimSuffix(filepath.Base(a[len(a)-1]), ".nmconnection")
				}
				if strings.Contains(line, "--get-values NAME connection show") {
					return candidate, nil
				}
				return run(ctx, n, a...)
			}
			_, err := m.Tasks.Start(context.Background(), "network-change", m.Work(Request{Interface: "wlan0", Action: "hotspot", SSID: "Jeehost", Password: "keep-this-private"}))
			if err != nil {
				t.Fatal(err)
			}
			pending := waitPending(t, m)
			if confirm {
				if err := m.Confirm(pending.ID, "192.168.1.22", false); err != nil {
					t.Fatal("Ethernet confirmation rejected", err)
				}
			}
			m.Tasks.Wait()
			path := m.path("/etc/NetworkManager/system-connections/jeehost-" + pending.ID + ".nmconnection")
			_, err = os.Stat(path)
			if confirm && err != nil || !confirm && !errors.Is(err, os.ErrNotExist) {
				items, _ := m.Tasks.List()
				t.Fatal("unexpected profile persistence", err, items, *calls)
			}
			tasks, err := m.Tasks.List()
			if err != nil {
				t.Fatal(err)
			}
			if confirm && tasks[0].Status != "succeeded" || !confirm && tasks[0].Status != "failed" {
				t.Fatal(tasks)
			}
			b, _ := json.Marshal(tasks)
			if strings.Contains(string(b), "keep-this-private") {
				t.Fatal("hotspot password exposed in task history")
			}
			if !confirm && !strings.Contains(strings.Join(*calls, "\n"), "connection delete") {
				t.Fatal("timed out hotspot profile not removed", tasks, *calls)
			}
		})
	}
}

func TestHotspotStopCanRestoreAndBlocksClientOnAnotherRadio(t *testing.T) {
	m, calls, _, _ := hotspotFixture(t)
	run := m.Run
	m.Run = func(ctx context.Context, n string, a ...string) (string, error) {
		line := strings.Join(a, " ")
		switch {
		case strings.Contains(line, "UUID,TYPE,AUTOCONNECT,DEVICE,FILENAME"):
			return wifiUUID + ":802-11-wireless:yes:wlan0:/etc/NetworkManager/system-connections/jeehost-" + wifiUUID + ".nmconnection", nil
		case strings.Contains(line, "--fields 802-11-wireless.mode,"):
			return profileReply(a[8], map[string]string{"802-11-wireless.mode": "ap", "connection.id": "jeehost-" + wifiUUID, "connection.interface-name": "wlan0", "ipv4.addresses": "10.42.0.1/24"}), nil
		}
		return run(ctx, n, a...)
	}
	for _, part := range []string{"device", "wireless"} {
		if err := os.MkdirAll(m.path("/sys/class/net/wlan1/"+part), 0700); err != nil {
			t.Fatal(err)
		}
	}
	r := Request{Interface: "wlan1", Action: "connect", SSID: "Maison", Password: "safe-password", Security: "wpa-psk"}
	if _, _, err := m.prepare(context.Background(), r); err == nil || !strings.Contains(err.Error(), "hotspot") {
		t.Fatal("client+AP accepted on separate radios", err)
	}
	p, apply, err := m.prepare(context.Background(), Request{Interface: "wlan0", Action: "hotspot-stop"})
	if err != nil {
		t.Fatal(err)
	}
	if len(p.WifiProfiles) != 1 || p.WifiProfiles[0].HotspotNetwork != "10.42.0.1/24" {
		t.Fatal(p)
	}
	if err := m.save(p); err != nil {
		t.Fatal(err)
	}
	if err := apply(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := m.undo(context.Background(), p); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(*calls, "\n"), "connection up uuid "+wifiUUID+" ifname wlan0") {
		t.Fatal("AP not restored", *calls)
	}
}

func existingHotspotFixture(t *testing.T) (*Manager, *[]string) {
	t.Helper()
	m, calls, _, _ := hotspotFixture(t)
	run := m.Run
	m.Run = func(ctx context.Context, n string, a ...string) (string, error) {
		line := strings.Join(a, " ")
		if strings.Contains(line, "UUID,TYPE,AUTOCONNECT,DEVICE,FILENAME") {
			return wifiUUID + ":802-11-wireless:yes:wlan0:/etc/NetworkManager/system-connections/jeehost-" + wifiUUID + ".nmconnection", nil
		}
		if strings.Contains(line, "--fields 802-11-wireless.mode,") {
			return profileReply(a[8], map[string]string{"802-11-wireless.mode": "ap", "connection.id": "jeehost-" + wifiUUID, "connection.interface-name": "wlan0", "ipv4.addresses": "10.42.0.1/24", "802-11-wireless.ssid": "Ancien hotspot"}), nil
		}
		return run(ctx, n, a...)
	}
	return m, calls
}

func TestInitialHotspotCommitsWithoutConfirmationButRejectsFailedActivation(t *testing.T) {
	for _, scenario := range []string{"success", "activation-error", "inactive", "missing-address"} {
		t.Run(scenario, func(t *testing.T) {
			m, calls, _, _ := hotspotFixture(t)
			m.Timeout = time.Millisecond
			run := m.Run
			m.Run = func(ctx context.Context, n string, a ...string) (string, error) {
				line := strings.Join(a, " ")
				if strings.Contains(line, "connection up uuid") && scenario == "activation-error" {
					return "", errors.New("private-secret-from-command")
				}
				out, err := run(ctx, n, a...)
				if strings.Contains(line, "--fields GENERAL.STATE,") && strings.Contains(out, "100 (connected)") {
					if scenario == "inactive" {
						return "GENERAL.STATE:30 (disconnected)", nil
					}
					if scenario == "missing-address" {
						out = strings.Split(out, "IP4.ADDRESS")[0]
					}
				}
				return out, err
			}
			task, err := m.Tasks.Run(context.Background(), "network-change", m.Work(Request{Interface: "wlan0", Action: "hotspot", SSID: "Jeehost", Password: "keep-this-private"}))
			if (err == nil) != (scenario == "success") {
				t.Fatal(task, err, *calls)
			}
			pending, e := m.PendingStatus()
			if e != nil || pending != nil {
				t.Fatal(pending, e)
			}
			files, _ := filepath.Glob(m.path("/etc/NetworkManager/system-connections/*.nmconnection"))
			if (len(files) == 1) != (scenario == "success") {
				t.Fatal(files, task, *calls)
			}
			b, _ := json.Marshal(task)
			if strings.Contains(string(b), "keep-this-private") || strings.Contains(string(b), "private-secret-from-command") {
				t.Fatal("secret exposed", string(b))
			}
			if scenario == "success" && !strings.Contains(strings.Join(*calls, "\n"), "--wait 90") {
				t.Fatal("activation timeout too short", *calls)
			}
		})
	}
}

func TestHotspotStatusRequiresObservedActiveProfile(t *testing.T) {
	m, _ := existingHotspotFixture(t)
	i := Interface{Name: "wlan0", Wireless: true, Profile: wifiUUID, Hotspot: true, Connected: false}
	r := m.HotspotStatus(context.Background(), []Interface{i})
	if !r.Enabled || r.Active || r.Address != "10.42.0.1" || r.ClientsKnown {
		t.Fatal(r)
	}
	i.Connected = true
	r = m.HotspotStatus(context.Background(), []Interface{i})
	if !r.Active || !r.ClientsKnown || len(r.Clients) != 0 {
		t.Fatal(r)
	}
	run := m.Run
	m.Run = func(ctx context.Context, name string, args ...string) (string, error) {
		if name == "iw" && strings.Contains(strings.Join(args, " "), "station dump") {
			return "", errors.New("driver unsupported")
		}
		return run(ctx, name, args...)
	}
	r = m.HotspotStatus(context.Background(), []Interface{i})
	if !r.Active || r.ClientsKnown || r.ClientsError == "" {
		t.Fatal("client lookup failure must not alter hotspot availability", r)
	}
	i.Profile = oldUUID
	if r = m.HotspotStatus(context.Background(), []Interface{i}); r.Active {
		t.Fatal("wrong profile reported active", r)
	}
}

func TestHotspotWPA2AndWPA3HaveDistinctSecurityAndPMF(t *testing.T) {
	for _, security := range []string{"wpa-psk", "sae"} {
		r := Request{Interface: "wlan0", Action: "hotspot", SSID: "Jeehost", Password: "safe-password", Security: security}
		if err := r.Validate(); err != nil {
			t.Fatal(err)
		}
		b := hotspotKeyfile(r, &Pending{ID: wifiUUID, Candidate: "jeehost-" + wifiUUID}, "10.42.0.1/24")
		pmf := "1"
		if security == "sae" {
			pmf = "3"
		}
		if !strings.Contains(b, "key-mgmt="+security+"\n") || !strings.Contains(b, "pmf="+pmf+"\n") || !strings.Contains(b, "autoconnect-priority=999\n") {
			t.Fatal("incorrect security", security)
		}
	}
}

func TestCancelledFirewallCheckIsNotSuccessfulSharing(t *testing.T) {
	m, _, _, _ := hotspotFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := m.hotspotForwarding(ctx, "wlan0", "10.42.0.1/24", wifiUUID, true); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if ready, err := m.hotspotFirewallReady(ctx, "wlan0", "10.42.0.1/24", wifiUUID); ready || !errors.Is(err, context.Canceled) {
		t.Fatal(ready, err)
	}
}

func TestHotspotVerificationWaitsForNetworkManagerProperties(t *testing.T) {
	m, _, _, _ := hotspotFixture(t)
	m.HotspotReadyTimeout = time.Second
	reads := 0
	m.Run = func(context.Context, string, ...string) (string, error) {
		reads++
		if reads == 1 {
			return "GENERAL.STATE:70 (ip-config)", nil
		}
		return "GENERAL.STATE:100 (connected)\nGENERAL.CON-UUID:" + wifiUUID + "\nIP4.ADDRESS[1]:10.42.0.1/24", nil
	}
	if err := m.verifyHotspot(context.Background(), "wlan0", wifiUUID, "10.42.0.1/24"); err != nil || reads != 2 {
		t.Fatal(err, reads)
	}
	if _, err := hotspotRules("wlan0", "10.42.0.1/24", strings.Repeat("-", 36)); err == nil {
		t.Fatal("malformed UUID accepted")
	}
}

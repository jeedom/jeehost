package network

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestProfileMultilinePreservesValuesAndRejectsIncompleteReads(t *testing.T) {
	m, _ := fixture(t)
	const fields = "ipv4.method,ipv4.dns,802-11-wireless.ssid"
	calls := 0
	m.Run = func(_ context.Context, name string, args ...string) (string, error) {
		calls++
		if name != "nmcli" || args[8] != fields || strings.Contains(strings.Join(args, " "), "--show-secrets") {
			t.Fatal(name, args)
		}
		return "ipv4.method:auto\nipv4.dns:\n802-11-wireless.ssid:  Maison : étage \\ wifi  ", nil
	}
	v, err := m.nmProfile(context.Background(), oldUUID, fields)
	if err != nil || calls != 1 || v["ipv4.method"] != "auto" || v["ipv4.dns"] != "" || v["802-11-wireless.ssid"] != "  Maison : étage \\ wifi  " {
		t.Fatal(v, err, calls)
	}
	m.Run = func(context.Context, string, ...string) (string, error) {
		return "ipv4.method:auto\n802-11-wireless.ssid:Maison", nil
	}
	if _, err := m.nmProfile(context.Background(), oldUUID, fields); err == nil {
		t.Fatal("missing DNS field accepted as an empty configuration")
	}
	m.Run = func(context.Context, string, ...string) (string, error) {
		return "ipv4.method:auto", errors.New("command failed")
	}
	if _, err := m.nmProfile(context.Background(), oldUUID, fields); err == nil {
		t.Fatal("partial failed read accepted")
	}
}

func TestUplinkInventoryBatchesAndRevalidatesCustomRoutes(t *testing.T) {
	m, _ := fixture(t)
	for _, name := range []string{"all", "eth0"} {
		writeFixture(t, m, "/proc/sys/net/ipv4/conf/"+name+"/rp_filter", "2")
	}
	profile := map[string]string{"ipv4.method": "auto"}
	deviceReads, profileReads := 0, 0
	m.Run = func(_ context.Context, name string, args ...string) (string, error) {
		line := strings.Join(args, " ")
		switch {
		case name == "busctl":
			return appliedPriorityReply(oldUUID, uplinkPriorities{100, 100, 100, 100}), nil
		case name == "ip":
			return `[{"metric":100}]`, nil
		case strings.Contains(line, "device show eth0"):
			deviceReads++
			return "GENERAL.STATE:100 (connected)\nGENERAL.TYPE:ethernet\nGENERAL.CON-UUID:" + oldUUID + "\nGENERAL.DBUS-PATH:/org/freedesktop/NetworkManager/Devices/1", nil
		case strings.Contains(line, "--fields ipv4.method,"):
			profileReads++
			return profileReply(args[8], profile), nil
		default:
			t.Fatal("unexpected command", name, args)
			return "", nil
		}
	}
	links, err := m.uplinkInventory(context.Background(), true)
	if err != nil || len(links) != 1 || deviceReads != 1 || profileReads != 1 {
		t.Fatal(links, err, deviceReads, profileReads)
	}
	for _, field := range []string{"ipv4.routes", "ipv4.routing-rules", "ipv6.routes", "ipv6.routing-rules"} {
		profile[field] = "custom route or rule"
		if _, err := m.uplinkInventory(context.Background(), true); err == nil {
			t.Fatal("changed routing not revalidated", field)
		}
		delete(profile, field)
	}
	profile["ipv4.method"] = "shared"
	if links, err := m.uplinkInventory(context.Background(), true); err != nil || len(links) != 0 {
		t.Fatal("shared network used as an Internet uplink", links, err)
	}
}

func TestWifiProfileInventorySharesOneCompleteRead(t *testing.T) {
	m, _ := fixture(t)
	values := map[string]string{
		"802-11-wireless.mode": "ap", "connection.id": "jeehost-" + wifiUUID,
		"802-11-wireless.ssid": "Jeehost : maison", "connection.interface-name": "wlan0", "ipv4.addresses": "10.42.0.1/24",
	}
	reads := 0
	m.Run = func(_ context.Context, _ string, args ...string) (string, error) {
		if strings.Contains(strings.Join(args, " "), "UUID,TYPE,AUTOCONNECT,DEVICE,FILENAME") {
			return wifiUUID + ":802-11-wireless:yes:--:/etc/NetworkManager/system-connections/jeehost-" + wifiUUID + ".nmconnection", nil
		}
		reads++
		return profileReply(args[8], values), nil
	}
	profiles, err := m.wifiProfiles(context.Background())
	// Un profil AP demande aussi sa sécurité, absente des profils clients ouverts.
	if err != nil || len(profiles) != 1 || reads != 2 || !profiles[0].Owned || profiles[0].SSID != values["802-11-wireless.ssid"] || profiles[0].Interface != "wlan0" || profiles[0].Address != "10.42.0.1/24" {
		t.Fatal(profiles, err, reads)
	}
	values["802-11-wireless.mode"] = "infrastructure"
	profiles, err = m.wifiProfiles(context.Background())
	if err != nil || profiles[0].Owned || profiles[0].Mode != "infrastructure" || reads != 3 {
		t.Fatal("profile change hidden by a stale cache", profiles, err)
	}
}

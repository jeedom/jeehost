package network

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestHotspotWPA3RequiresSupplicant210OrNewer(t *testing.T) {
	for _, tc := range []struct {
		version string
		allowed bool
	}{
		{"wpa_supplicant v2.8", false},
		{"wpa_supplicant v2.9\nCopyright (c) 2003-2019", false},
		{"wpa_supplicant v2.9.0-21+deb11u3", false},
		{"wpa_supplicant v2.9-devel", false},
		{"wpa_supplicant v2.10", true},
		{"wpa_supplicant v2.10.0\r\nCopyright", true},
		{"wpa_supplicant v2.10-12+deb12u3", true},
		{"wpa_supplicant v2.11", true},
		{"wpa_supplicant v3.0", true},
		{"", false},
		{"unrecognized PRIVATE-OUTPUT", false},
		{"wpa_supplicant vunknown PRIVATE-OUTPUT", false},
		{"wpa_supplicant v999999999999999999999.0", false},
	} {
		t.Run(tc.version, func(t *testing.T) {
			m, _ := fixture(t)
			m.Run = func(_ context.Context, name string, args ...string) (string, error) {
				if name != "wpa_supplicant" || strings.Join(args, " ") != "-v" {
					t.Fatal("unexpected command", name, args)
				}
				return tc.version, nil
			}
			allowed, reason := m.hotspotWPA3(context.Background())
			if allowed != tc.allowed || allowed != (reason == "") || strings.Contains(reason, "PRIVATE") {
				t.Fatal(allowed, reason)
			}
		})
	}
}

func TestHotspotRejectsBuggyOrUnknownSAEBeforeMutationOrSecretRead(t *testing.T) {
	for _, fail := range []bool{false, true} {
		m, calls, _, _ := hotspotFixture(t)
		run := m.Run
		m.Run = func(ctx context.Context, name string, args ...string) (string, error) {
			if name == "wpa_supplicant" {
				if fail {
					return "PRIVATE-OUTPUT", errors.New("PRIVATE-ERROR")
				}
				return "wpa_supplicant v2.9", nil
			}
			return run(ctx, name, args...)
		}
		r := Request{Interface: "wlan0", Action: "hotspot", SSID: "Jeehost", Security: "sae", Password: "private-password"}
		if err := r.Validate(); err != nil {
			t.Fatal(err)
		}
		if _, _, err := m.prepare(context.Background(), r); err == nil || !strings.Contains(err.Error(), "WPA3 indisponible") || strings.Contains(err.Error(), "PRIVATE") {
			t.Fatal("unsupported SAE accepted or failure leaked", err)
		}
		for _, call := range *calls {
			if strings.Contains(call, "connection load") || strings.Contains(call, "connection modify") || strings.Contains(call, "connection up") || strings.Contains(call, "--show-secrets") {
				t.Fatal("unsupported SAE reached mutation or secret read", call)
			}
		}
		// WPA2 remains usable even if reading the supplicant version fails.
		r.Security = "wpa-psk"
		if _, _, err := m.prepare(context.Background(), r); err != nil {
			t.Fatal("WPA2 unnecessarily blocked", err)
		}
	}
}

func TestHotspotObservationReportsVersionRestrictionWithoutChangingExistingSAE(t *testing.T) {
	m, calls := existingHotspotFixture(t)
	run := m.Run
	version := "wpa_supplicant v2.9"
	m.Run = func(ctx context.Context, name string, args ...string) (string, error) {
		if name == "wpa_supplicant" {
			return version, nil
		}
		if strings.Contains(strings.Join(args, " "), "--fields 802-11-wireless.mode,") {
			return profileReply(args[8], map[string]string{"802-11-wireless.mode": "ap", "connection.id": "jeehost-" + wifiUUID, "connection.interface-name": "wlan0", "ipv4.addresses": "10.42.0.1/24", "802-11-wireless-security.key-mgmt": "sae"}), nil
		}
		return run(ctx, name, args...)
	}
	interfaces := []Interface{{Name: "wlan0", Wireless: true, Hotspot: true, Connected: true, Profile: wifiUUID}}
	r := m.HotspotStatus(context.Background(), interfaces)
	if r == nil || r.WPA3Available || !strings.Contains(r.WPA3Reason, "2.9") || !r.Enabled || r.Security != "sae" || r.Reason != "" {
		t.Fatal("existing hotspot changed by observation", r)
	}
	version = "wpa_supplicant v2.10"
	if r = m.HotspotStatus(context.Background(), interfaces); !r.WPA3Available || r.WPA3Reason != "" {
		t.Fatal("an upgraded supplicant remains blocked", r)
	}
	for _, call := range *calls {
		if strings.Contains(call, "connection modify") || strings.Contains(call, "connection up") || strings.Contains(call, "--show-secrets") {
			t.Fatal("observation changed a profile or read a key", call)
		}
	}
}

package network

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
)

func TestHotspotPasswordIsReadOnlyOnDemandForOwnedEnabledProfile(t *testing.T) {
	m, _ := existingHotspotFixture(t)
	secret := ` saved:password\with-spaces `
	run := m.Run
	reads := 0
	m.Run = func(ctx context.Context, name string, args ...string) (string, error) {
		line := strings.Join(args, " ")
		if strings.Contains(line, "--show-secrets") {
			reads++
			if !strings.Contains(line, "--get-values 802-11-wireless-security.psk connection show uuid "+wifiUUID) || strings.Contains(line, secret) {
				t.Fatal(name, args)
			}
			return secret, nil
		}
		return run(ctx, name, args...)
	}
	r := m.HotspotStatus(context.Background(), []Interface{{Name: "wlan0", Wireless: true, Hotspot: true, Connected: true, Profile: wifiUUID}})
	b, _ := json.Marshal(r)
	if reads != 0 || strings.Contains(string(b), secret) || r.Profile != wifiUUID {
		t.Fatal("observation read or exposed a password", reads, string(b))
	}
	got, err := m.HotspotPassword(context.Background(), wifiUUID)
	if err != nil || got != secret || reads != 1 {
		t.Fatal("password not preserved exactly", err, reads)
	}
	for _, profile := range []string{oldUUID, "invalid"} {
		if _, err := m.HotspotPassword(context.Background(), profile); err == nil {
			t.Fatal("foreign/stale profile allowed")
		}
	}
	if reads != 1 {
		t.Fatal("foreign/stale profile reached a secret read")
	}
	m.Run = func(ctx context.Context, name string, args ...string) (string, error) {
		if strings.Contains(strings.Join(args, " "), "--show-secrets") {
			return "", errors.New("PRIVATE-COMMAND-OUTPUT")
		}
		return run(ctx, name, args...)
	}
	if _, err := m.HotspotPassword(context.Background(), wifiUUID); err == nil || strings.Contains(err.Error(), "PRIVATE") {
		t.Fatal("secret read failed without a sanitized error")
	}
}

func TestHotspotEmptyPasswordRetainsKeyBeforeChangingProfile(t *testing.T) {
	m, _ := existingHotspotFixture(t)
	run := m.Run
	secret := "retained-password"
	m.Run = func(ctx context.Context, name string, args ...string) (string, error) {
		line := strings.Join(args, " ")
		if strings.Contains(line, "--show-secrets") {
			return secret, nil
		}
		if strings.Contains(line, "connection load") {
			return "", errors.New("stop fixture after writing keyfile")
		}
		if strings.Contains(line, secret) {
			t.Fatal("password in command arguments")
		}
		return run(ctx, name, args...)
	}
	r := Request{Interface: "wlan0", Action: "hotspot", SSID: "Nouveau nom"}
	if err := r.Validate(); err != nil {
		t.Fatal(err)
	}
	p, apply, err := m.prepare(context.Background(), r)
	if err != nil {
		t.Fatal(err)
	}
	if err = m.save(p); err != nil {
		t.Fatal(err)
	}
	if err = apply(context.Background()); err == nil {
		t.Fatal("fixture should stop after keyfile write")
	}
	contents, err := os.ReadFile(m.path(p.NewFile))
	if err != nil || !strings.Contains(string(contents), "psk="+secret) {
		t.Fatal("new keyfile did not retain the existing key", err)
	}
	plan, _ := json.Marshal(p)
	if strings.Contains(string(plan), secret) {
		t.Fatal("retained key leaked into transaction")
	}
	m, _, _, _ = hotspotFixture(t)
	if _, _, err := m.prepare(context.Background(), r); err == nil {
		t.Fatal("a new hotspot accepted an empty password")
	}
}

func TestHotspotRetainedHexWPA2KeyCannotSilentlyDowngradeWPA3(t *testing.T) {
	m, _ := existingHotspotFixture(t)
	run := m.Run
	m.Run = func(ctx context.Context, name string, args ...string) (string, error) {
		if strings.Contains(strings.Join(args, " "), "--show-secrets") {
			return strings.Repeat("a", 64), nil
		}
		return run(ctx, name, args...)
	}
	r := Request{Interface: "wlan0", Action: "hotspot", SSID: "Jeehost", Security: "sae"}
	if _, _, err := m.prepare(context.Background(), r); err == nil {
		t.Fatal("WPA3 accepted an incompatible retained WPA2 key")
	}
}

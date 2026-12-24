package network

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/jeedom/jeehost/internal/atomicfile"
)

func TestHotspotReconcileSkipsInventoryWithoutWirelessInterface(t *testing.T) {
	m, _ := fixture(t)
	calls := 0
	m.Run = func(context.Context, string, ...string) (string, error) {
		calls++
		return "", errors.New("unexpected command")
	}
	m.setNetworkDiagnostic("radio", errors.New("ancien diagnostic"))
	m.ReconcileHotspotRadio(context.Background())
	m.ReconcileHotspot(context.Background())
	if calls != 0 {
		t.Fatal("NetworkManager inventory without any Wi-Fi interface", calls)
	}
	if m.hotspotDiagnosticMessage() != "" {
		t.Fatal("resolved radio diagnostic retained", m.hotspotDiagnosticMessage())
	}
	// Un état de radio enregistré (matériel retiré) garde le contrôle complet.
	if err := atomicfile.WriteJSON(m.hotspotRadioPath(), &hotspotRadioState{ID: wifiUUID, Interface: "wlan0", Radio: "phy0", Devices: []hotspotRadioDevice{{Name: "wlan1", Managed: true}}}); err != nil {
		t.Fatal(err)
	}
	m.ReconcileHotspotRadio(context.Background())
	if calls == 0 {
		t.Fatal("saved radio state skipped")
	}
}

func TestMonitorCycleSharesOneSuccessfulWifiInventory(t *testing.T) {
	m, _ := fixture(t)
	inventories, fail := 0, true
	m.Run = func(_ context.Context, _ string, a ...string) (string, error) {
		if strings.Contains(strings.Join(a, " "), "UUID,TYPE,AUTOCONNECT,DEVICE,FILENAME") {
			inventories++
			if fail {
				return "", errors.New("indisponible")
			}
		}
		return "", nil
	}
	read := m.cycleWifiProfiles()
	if _, err := read(context.Background()); err == nil {
		t.Fatal("error hidden")
	}
	fail = false
	for i := 0; i < 3; i++ {
		if _, err := read(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if inventories != 2 {
		t.Fatal("errors must not be cached and successes must be shared", inventories)
	}
	// Un nouveau cycle relit toujours NetworkManager.
	if _, err := m.cycleWifiProfiles()(context.Background()); err != nil || inventories != 3 {
		t.Fatal("profiles cached across cycles", inventories, err)
	}
}

// nmcli n'imprime aucune ligne pour un réglage absent du profil : c'est le cas
// de 802-11-wireless-security pour un Wi-Fi client ouvert.
func TestWifiProfilesAcceptsOpenClientWithoutSecuritySetting(t *testing.T) {
	const apUUID = "33333333-3333-4333-8333-333333333333"
	m, _ := fixture(t)
	apSecurity := "wpa-psk"
	m.Run = func(_ context.Context, _ string, a ...string) (string, error) {
		line := strings.Join(a, " ")
		if strings.Contains(line, "UUID,TYPE,AUTOCONNECT,DEVICE,FILENAME") {
			return wifiUUID + ":802-11-wireless:yes:wlan0:/etc/NetworkManager/system-connections/ouvert.nmconnection\n" +
				apUUID + ":802-11-wireless:no:--:/etc/NetworkManager/system-connections/jeehost-" + apUUID + ".nmconnection", nil
		}
		values := map[string]string{"802-11-wireless.mode": "infrastructure", "connection.id": "ouvert", "802-11-wireless.ssid": "Libre", "connection.interface-name": "", "ipv4.addresses": ""}
		if a[len(a)-1] == apUUID {
			values = map[string]string{"802-11-wireless.mode": "ap", "connection.id": "jeehost-" + apUUID, "802-11-wireless.ssid": "Jeehost", "connection.interface-name": "wlan0", "ipv4.addresses": "10.42.0.1/24"}
			if apSecurity != "" {
				values["802-11-wireless-security.key-mgmt"] = apSecurity
			}
		}
		var rows []string
		for _, field := range strings.Split(a[8], ",") {
			if value, ok := values[field]; ok {
				rows = append(rows, field+":"+value)
			}
		}
		return strings.Join(rows, "\n"), nil
	}
	profiles, err := m.wifiProfiles(context.Background())
	if err != nil || len(profiles) != 2 {
		t.Fatal("open client profile rejected", profiles, err)
	}
	if profiles[0].Mode != "infrastructure" || profiles[0].Security != "" || profiles[0].Owned {
		t.Fatal("open client misread", profiles[0])
	}
	if profiles[1].Mode != "ap" || !profiles[1].Owned || profiles[1].Security != "wpa-psk" || profiles[1].SSID != "Jeehost" {
		t.Fatal("hotspot misread", profiles[1])
	}
	// Un profil AP sans sécurité lisible reste refusé.
	apSecurity = ""
	if _, err := m.wifiProfiles(context.Background()); err == nil || !strings.Contains(err.Error(), "incomplète") {
		t.Fatal("hotspot without key-mgmt accepted", err)
	}
}

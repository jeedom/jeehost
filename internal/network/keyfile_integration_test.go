package network

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// Export real generated profiles for an offline libnm round trip. No daemon,
// privileged network operation or additional package is used by the Go suite.
// The optional validation runs on Debian 11/12/13 outside the short release CI.
func TestExportNetworkManagerProfiles(t *testing.T) {
	dir := os.Getenv("JEEHOST_NM_PROFILE_DIR")
	if dir == "" {
		t.Skip("optional offline libnm validation")
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	expected := map[string]map[string]string{}
	write := func(name string, data []byte, values map[string]string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name+".nmconnection"), data, 0600); err != nil {
			t.Fatal(err)
		}
		expected[name] = values
	}
	for _, security := range []string{"wpa-psk", "sae"} {
		r := Request{Interface: "wlan0", Action: "hotspot", SSID: "  Jeehost : été \\ ", Password: "  key;with\\spaces #  ", Security: security}
		if err := r.Validate(); err != nil {
			t.Fatal(err)
		}
		p := &Pending{ID: wifiUUID, Candidate: "jeehost-" + wifiUUID}
		write("hotspot-"+security, []byte(hotspotKeyfile(r, p, "10.42.0.1/24")), map[string]string{"method": "shared", "ssid": r.SSID, "psk": r.Password, "security": security})
		r.Action = "connect"
		write("client-"+security, []byte(wifiKeyfile(r, p)), map[string]string{"method": "auto", "ssid": r.SSID, "psk": r.Password, "security": security})
	}
	for _, method := range []string{"auto", "manual"} {
		p := newImported("eth0")
		p.UUID = oldUUID
		p.IPv4.Method = method
		if method == "manual" {
			p.IPv4.Addresses = []string{"192.168.1.20/24"}
			p.IPv4.Gateway = "192.168.1.1"
			p.IPv4.DNS = []string{"192.168.1.1"}
		}
		write("ethernet-"+method, importKeyfile(p), map[string]string{"method": method})
	}
	b, err := json.Marshal(expected)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "expected.json"), b, 0600); err != nil {
		t.Fatal(err)
	}
}

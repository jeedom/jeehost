package network

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
)

func TestNetworkSetupManagedEthernetWithoutProfileIsImported(t *testing.T) {
	for _, source := range []bool{false, true} {
		m, _ := setupFixture(t, true)
		if err := os.Remove(m.path("/etc/NetworkManager/system-connections/existing.nmconnection")); err != nil {
			t.Fatal(err)
		}
		m.Addresses = func(string) ([]string, error) { return nil, nil }
		if source {
			writeFixture(t, m, "/etc/network/interfaces", "auto eth0\niface eth0 inet static\n address 192.168.1.22/24\n gateway 192.168.1.1\n dns-nameservers 192.168.1.1\n")
		}
		run := m.Run
		m.Run = func(ctx context.Context, n string, a ...string) (string, error) {
			if n == "nmcli" && strings.Contains(strings.Join(a, " "), "--mode multiline") {
				return "GENERAL.STATE:30 (disconnected)\nGENERAL.CON-UUID:--", nil
			}
			return run(ctx, n, a...)
		}
		setupRun(t, m, true)
		s := setupStateAt(t, m, "awaiting-reboot")
		if len(s.Profiles) != 1 || s.Profiles[0].Name != "eth0" {
			t.Fatal("managed Ethernet has no persistent replacement", s.Profiles)
		}
		profile := s.Profiles[0]
		if source && (profile.IPv4.Method != "manual" || len(profile.IPv4.Addresses) != 1 || profile.IPv4.Addresses[0] != "192.168.1.22/24") {
			t.Fatal("old static settings were replaced by DHCP", profile)
		}
		if !source && profile.IPv4.Method != "auto" {
			t.Fatal(profile)
		}
		if im, _ := m.fileImage(m.profilePath(s, profile)); im.Kind != "file" || im.Mode != 0600 {
			t.Fatal("import is not durable", im)
		}
	}
}

func TestNetworkSetupExternalConnectionRequiresPersistentImport(t *testing.T) {
	m, f := setupFixture(t, true)
	f.units["networking.service"] = unitState{Name: "networking.service", Load: "loaded", Active: "active", Enabled: "enabled"}
	writeFixture(t, m, "/etc/network/interfaces", "auto eth0\niface eth0 inet dhcp\n")
	run := m.Run
	m.Run = func(ctx context.Context, n string, a ...string) (string, error) {
		out, err := run(ctx, n, a...)
		if n == "nmcli" && strings.Contains(strings.Join(a, " "), "--get-values UUID,TYPE,FILENAME") {
			return oldUUID + ":ethernet:/run/NetworkManager/system-connections/temporary.nmconnection", nil
		}
		return out, err
	}
	setupRun(t, m, true)
	s := setupStateAt(t, m, "awaiting-reboot")
	if len(s.Profiles) != 1 || s.Profiles[0].IPv4.Method != "auto" {
		t.Fatal("temporary connection survived only in memory", s.Profiles)
	}
}

func TestNetworkSetupPreservesDisconnectedPersistentProfile(t *testing.T) {
	m, _ := setupFixture(t, true)
	run := m.Run
	m.Addresses = func(string) ([]string, error) { return nil, nil }
	m.Run = func(ctx context.Context, n string, a ...string) (string, error) {
		if n == "nmcli" && strings.Contains(strings.Join(a, " "), "--mode multiline") {
			return "GENERAL.STATE:30 (disconnected)\nGENERAL.CON-UUID:--", nil
		}
		return run(ctx, n, a...)
	}
	units, err := m.networkUnits(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	s, err := m.setupPlan(context.Background(), units, true, true)
	if err != nil || len(s.Profiles) != 0 {
		t.Fatal("existing inactive profile was replaced", s, err)
	}
}

func TestNetworkSetupRefusesUnknownPersistentProfilesBeforeMutation(t *testing.T) {
	for _, ambiguous := range []bool{false, true} {
		m, f := setupFixture(t, true)
		run := m.Run
		m.Addresses = func(string) ([]string, error) { return nil, nil }
		m.Run = func(ctx context.Context, n string, a ...string) (string, error) {
			args := strings.Join(a, " ")
			if n == "nmcli" && strings.Contains(args, "--mode multiline") {
				return "GENERAL.STATE:30 (disconnected)\nGENERAL.CON-UUID:--", nil
			}
			if n == "nmcli" && strings.Contains(args, "--get-values UUID,TYPE,FILENAME") && !ambiguous {
				return "", errors.New("bus unavailable")
			}
			if n == "nmcli" && strings.Contains(args, "--get-values CONNECTIONS.AVAILABLE-CONNECTIONS") && ambiguous {
				return "", nil
			}
			return run(ctx, n, a...)
		}
		if _, err := m.Tasks.Run(context.Background(), "network-manager", m.InstallNetworkManagerWork()); err == nil {
			t.Fatal("unknown profile state allowed migration")
		}
		for _, call := range f.calls {
			if strings.HasPrefix(call, "systemctl disable ") || strings.HasPrefix(call, "apt-get ") {
				t.Fatal("unknown profiles triggered a host change", call)
			}
		}
	}
}

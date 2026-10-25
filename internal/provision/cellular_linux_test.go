package provision

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCellularDependenciesAreOptInBoundedAndDoNotMigrateNetwork(t *testing.T) {
	for _, tc := range []struct {
		name          string
		nm, installed bool
		policy        string
		wantError     bool
	}{
		{"missing network manager", false, false, "", true},
		{"already installed", true, true, "", false},
		{"install fixed packages", true, false, "release o=Debian,n=bookworm", false},
		{"reject different release", true, false, "release o=Debian,n=trixie", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			if err := os.MkdirAll(filepath.Join(root, "etc"), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(root, "etc/os-release"), []byte("ID=debian\nVERSION_ID=12\n"), 0600); err != nil {
				t.Fatal(err)
			}
			calls := []string{}
			m := Maintainer{Root: root, Run: func(ctx context.Context, name string, args ...string) ([]byte, error) {
				line := name + " " + strings.Join(args, " ")
				calls = append(calls, line)
				if name == "systemctl" && strings.Contains(line, "NetworkManager") && !tc.nm {
					return nil, errors.New("absent")
				}
				if name == "dpkg-query" {
					out := ""
					if tc.installed {
						for _, p := range CellularPackages {
							out += p + "\tinstalled\n"
						}
					}
					return []byte(out), nil
				}
				if name == "apt-cache" {
					return []byte(tc.policy), nil
				}
				return nil, nil
			}}
			err := m.EnsureCellular(context.Background(), func(string) error { return nil })
			if (err != nil) != tc.wantError {
				t.Fatal(err)
			}
			all := strings.Join(calls, "\n")
			if !tc.nm || tc.installed {
				if strings.Contains(all, "apt-get") {
					t.Fatal(all)
				}
			}
			if strings.Contains(all, "install network-manager") || strings.Contains(all, "enable --now NetworkManager") || strings.Contains(all, " upgrade") || strings.Contains(all, "autoremove") {
				t.Fatal(all)
			}
			if tc.nm && !tc.installed && !tc.wantError {
				if !strings.Contains(all, "--no-remove --no-install-recommends --no-upgrade install modemmanager usb-modeswitch usb-modeswitch-data ppp") {
					t.Fatal(all)
				}
			}
		})
	}
}

func TestNetworkManagerPackagesAreFixedOptInAndNeverStartedHere(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "etc"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "etc/os-release"), []byte("ID=debian\nVERSION_ID=12\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, remove := range []bool{false, true} {
		calls := []string{}
		m := Maintainer{Root: root, Run: func(_ context.Context, n string, a ...string) ([]byte, error) {
			line := n + " " + strings.Join(a, " ")
			calls = append(calls, line)
			if n == "apt-cache" {
				return []byte("release o=Debian,n=bookworm"), nil
			}
			if n == "apt-get" && strings.Contains(line, "--simulate") && remove {
				return []byte("Remv ifupdown [1.0]"), nil
			}
			return nil, nil
		}}
		err := m.EnsureNetworkManager(context.Background(), func(string) error { return nil })
		if (err != nil) != remove {
			t.Fatal(err)
		}
		all := strings.Join(calls, "\n")
		if strings.Contains(all, "systemctl") || strings.Contains(all, "autoremove") {
			t.Fatal(all)
		}
		if !strings.Contains(all, "--no-remove --no-install-recommends --no-upgrade install network-manager wpasupplicant iproute2") {
			t.Fatal(all)
		}
		if remove && strings.Contains(all, "--yes") {
			t.Fatal("removal plan reached installation", all)
		}
	}
}

func TestHotspotInstallsOnlyFixedMissingPackages(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "etc"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "etc/os-release"), []byte("ID=debian\nVERSION_ID=12\n"), 0600); err != nil {
		t.Fatal(err)
	}
	calls := []string{}
	m := Maintainer{Root: root, Run: func(_ context.Context, n string, a ...string) ([]byte, error) {
		line := n + " " + strings.Join(a, " ")
		calls = append(calls, line)
		if n == "dpkg-query" {
			return []byte("nftables\tinstalled\n"), nil
		}
		if n == "apt-cache" {
			return []byte("release o=Debian,n=bookworm"), nil
		}
		return nil, nil
	}}
	if err := m.EnsureHotspot(context.Background(), func(string) error { return nil }); err != nil {
		t.Fatal(err)
	}
	all := strings.Join(calls, "\n")
	if !strings.Contains(all, "--no-remove --no-install-recommends --no-upgrade install dnsmasq-base iw") || strings.Contains(all, "install dnsmasq-base nftables") || strings.Contains(all, "systemctl") || strings.Contains(all, "hostapd") {
		t.Fatal(all)
	}
}

package provision

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestChronyPackageMigrationIsFixedAndRejectsOtherRemovals(t *testing.T) {
	for _, release := range []string{"11", "12", "13"} {
		for _, removal := range []string{"", "systemd-timesyncd", "ntp", "ntpsec", "openntpd", "ntpd-rs", "network-manager", "systemd", "unrelated-app"} {
			t.Run(release+"/"+removal, func(t *testing.T) {
				root := t.TempDir()
				os.MkdirAll(filepath.Join(root, "etc"), 0755)
				os.WriteFile(filepath.Join(root, "etc/os-release"), []byte("ID=debian\nVERSION_ID="+release+"\n"), 0644)
				codename, _, _ := EngineVersion(release)
				calls := []string{}
				m := Maintainer{Root: root, Run: func(ctx context.Context, n string, a ...string) ([]byte, error) {
					line := n + " " + strings.Join(a, " ")
					calls = append(calls, line)
					if n == "apt-cache" {
						return []byte("release o=Debian,n=" + codename), nil
					}
					if n == "apt-get" && strings.Contains(line, "--simulate") && removal != "" {
						return []byte("Remv " + removal + ":amd64 [1.0]\nInst chrony (4.0 Debian)"), nil
					}
					return nil, nil
				}}
				err := m.EnsureChrony(context.Background(), func(string) error { return nil })
				forbidden := removal == "network-manager" || removal == "systemd" || removal == "unrelated-app"
				if (err != nil) != forbidden {
					t.Fatal(removal, err)
				}
				all := strings.Join(calls, "\n")
				if strings.Contains(all, "--yes") == forbidden {
					t.Fatal("unexpected installation after plan", all)
				}
				if !strings.Contains(all, "--no-install-recommends --no-upgrade install chrony") || strings.Contains(all, "autoremove") || strings.Contains(all, "--purge") || strings.Contains(all, "systemctl") {
					t.Fatal(all)
				}
				if !strings.Contains(all, "APT::Get::Purge=false") {
					t.Fatal("configurations might be purged", all)
				}
			})
		}
	}
}

func TestInstalledChronyNeverRunsAPTOrServiceCommands(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "etc"), 0755)
	os.WriteFile(filepath.Join(root, "etc/os-release"), []byte("ID=debian\nVERSION_ID=12\n"), 0644)
	m := Maintainer{Root: root, Run: func(ctx context.Context, n string, a ...string) ([]byte, error) {
		if n != "dpkg-query" {
			t.Error("unexpected command", n, a)
		}
		return []byte("chrony\tinstalled\n"), nil
	}}
	if err := m.EnsureChrony(context.Background(), func(string) error { return nil }); err != nil {
		t.Fatal(err)
	}
}

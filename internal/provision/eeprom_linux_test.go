package provision

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEEPROMAPTIsTargetedAndPreservesProtections(t *testing.T) {
	for _, scenario := range []string{"update", "held", "other-distribution", "removal", "held-dependency", "unknown-version", "offline", "downgrade"} {
		t.Run(scenario, func(t *testing.T) {
			root := t.TempDir()
			os.MkdirAll(filepath.Join(root, "etc"), 0755)
			os.WriteFile(filepath.Join(root, "etc/os-release"), []byte("ID=debian\nVERSION_ID=13\n"), 0600)
			upgraded := false
			m := Maintainer{Root: root, Run: func(ctx context.Context, name string, args ...string) ([]byte, error) {
				if _, ok := ctx.Deadline(); !ok {
					t.Fatal("missing command deadline")
				}
				command := strings.Join(args, " ")
				if strings.Contains(command, "dist-upgrade") || strings.Contains(command, "autoremove") || strings.Contains(command, "--allow-change-held-packages") || strings.HasSuffix(command, " upgrade") {
					t.Fatal("general or forced OS mutation", command)
				}
				switch name {
				case "apt-get":
					if strings.HasSuffix(command, " update") {
						if scenario == "offline" {
							return nil, errors.New("offline")
						}
						return nil, nil
					}
					if strings.Contains(command, "--simulate") {
						if scenario == "removal" {
							return []byte("Remv protected [1]\n"), nil
						}
						if scenario == "held-dependency" {
							return []byte("Inst dependency [1] (2 Repo:13/stable [all])\n"), nil
						}
						return []byte("Inst rpi-eeprom [1] (2 Repo:13/stable [all])\n"), nil
					}
					if !strings.Contains(command, "--no-remove --only-upgrade install rpi-eeprom") {
						t.Fatal("not a targeted upgrade", command)
					}
					upgraded = true
					return nil, nil
				case "apt-cache":
					if command == "policy" {
						codename := "trixie"
						if scenario == "other-distribution" {
							codename = "bookworm"
						}
						return []byte("release o=Debian,n=" + codename), nil
					}
					if scenario == "unknown-version" {
						return []byte("Candidate: (none)"), nil
					}
					return []byte("Installed: 1\nCandidate: 2\n"), nil
				case "apt-mark":
					if scenario == "held" {
						return []byte("rpi-eeprom\n"), nil
					}
					if scenario == "held-dependency" {
						return []byte("dependency\n"), nil
					}
					return nil, nil
				case "dpkg-query":
					return []byte("installed\t2\n"), nil
				case "dpkg":
					if scenario == "downgrade" {
						return nil, errors.New("not greater")
					}
					return nil, nil
				}
				t.Fatalf("unexpected command %s %v", name, args)
				return nil, nil
			}}
			_, err := m.UpgradeEEPROM(context.Background(), func(string) error { return nil })
			if scenario == "update" {
				if err != nil || !upgraded {
					t.Fatal(err, upgraded)
				}
			} else if err == nil || upgraded {
				t.Fatal("protection bypassed", err, upgraded)
			}
		})
	}
}

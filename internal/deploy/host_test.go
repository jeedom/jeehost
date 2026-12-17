package deploy

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeedom/jeehost/internal/atomicfile"
	"github.com/jeedom/jeehost/internal/provision"
)

func TestHostMaintenancePreservesModesAndResumesAfterAPTFailure(t *testing.T) {
	for _, mode := range []string{"auto", "manual", "maintenance"} {
		for _, running := range []bool{true, false} {
			t.Run(mode+map[bool]string{true: "-running", false: "-stopped"}[running], func(t *testing.T) {
				m, f := fixture(t)
				run(t, m)
				s, _ := LoadState(m.StatePath)
				s.Mode = mode
				if !running {
					s.Desired = "stopped"
					f.container.State.Running = false
					f.container.State.Status = "exited"
				}
				if err := SaveState(m.StatePath, s); err != nil {
					t.Fatal(err)
				}
				root := t.TempDir()
				os.MkdirAll(filepath.Join(root, "etc"), 0700)
				os.WriteFile(filepath.Join(root, "etc/os-release"), []byte("ID=debian\nVERSION_ID=13\n"), 0600)
				fail := true
				upgrades := 0
				m.HostMaintenance = provision.Maintainer{Root: root, Run: func(ctx context.Context, name string, args ...string) ([]byte, error) {
					joined := strings.Join(args, " ")
					if name == "apt-cache" {
						return []byte("release o=Debian,n=trixie"), nil
					}
					if strings.Contains(joined, "--simulate") {
						return []byte("Inst docker-ce [1] (2 Docker:trixie [amd64])"), nil
					}
					if strings.HasSuffix(joined, "upgrade") {
						upgrades++
						if fail {
							return nil, errors.New("APT locked")
						}
						f.container.State.Running = false
						f.container.State.Status = "exited"
					}
					return nil, nil
				}}
				work := func(apply bool) error {
					_, err := m.Tasks.Run(context.Background(), "host-test", m.HostWork(apply))
					return err
				}
				if err := work(false); err != nil {
					t.Fatal(err)
				}
				if m.HostStatus().Status != "available" || upgrades != 0 {
					t.Fatal("check installed packages")
				}
				if err := work(true); err == nil {
					t.Fatal("APT failure hidden")
				}
				pending, err := LoadState(m.StatePath)
				if err != nil || pending.HostChange == nil || pending.Mode != "maintenance" {
					t.Fatal(pending, err)
				}
				if _, err = m.Action(context.Background(), "start", ""); err == nil {
					t.Fatal("action allowed during host maintenance")
				}
				if err = m.Tick(context.Background()); err != nil {
					t.Fatal(err)
				}
				m.Tasks.Wait()
				fail = false
				if err = work(true); err != nil {
					t.Fatal(err)
				}
				after, err := LoadState(m.StatePath)
				if err != nil || after.HostChange != nil || after.Mode != mode || after.Desired != s.Desired || f.container.State.Running != running || f.creates != 1 || len(f.volumes) != 2 || upgrades != 2 {
					t.Fatal("host maintenance changed intent/storage", after, err)
				}
				if m.HostStatus().Status != "updated" {
					t.Fatal(m.HostStatus())
				}
			})
		}
	}
}

func TestHostUpgradeBlockedByPendingEEPROM(t *testing.T) {
	m, _ := fixture(t)
	if err := atomicfile.WriteJSON(filepath.Join(filepath.Dir(m.StatePath), "eeprom.json"), map[string]any{"status": "reboot_required", "reboot_required": true}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Tasks.Run(context.Background(), "host-update", m.HostWork(true)); err == nil || !strings.Contains(err.Error(), "EEPROM") {
		t.Fatal("host upgrade bypassed pending EEPROM", err)
	}
}

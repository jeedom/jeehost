package provision

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jeedom/jeego/internal/atomicfile"
)

func TestUnattendedOptInAndDisable(t *testing.T) {
	root := t.TempDir()
	write := func(name, data string, mode os.FileMode) {
		t.Helper()
		if err := atomicfile.Write(filepath.Join(root, name), []byte(data), mode); err != nil {
			t.Fatal(err)
		}
	}
	write("etc/os-release", "ID=debian\nVERSION_ID=13\n", 0644)
	config := filepath.Join(root, unattendedConfig)
	installed, timers, blocked := false, false, true
	m := Maintainer{Root: root, Run: func(_ context.Context, name string, args ...string) ([]byte, error) {
		policy, _ := os.ReadFile(config)
		switch name {
		case "apt-config":
			if strings.Contains(string(policy), `Unattended-Upgrade "1"`) {
				return []byte("Periodic='1'\nUpgrade='1'\nLists='1'\n"), nil
			}
			return []byte("Upgrade='0'\n"), nil
		case "dpkg-query":
			if installed {
				return []byte("unattended-upgrades\tinstalled\n"), nil
			}
		case "apt-cache":
			return []byte("release o=Debian,n=trixie"), nil
		case "apt-get":
			if string(policy) != unattendedOff || installed {
				t.Fatal("unexpected package operation", args)
			}
			if strings.Contains(strings.Join(args, " "), "--yes") {
				if args[len(args)-1] != "unattended-upgrades" {
					t.Fatal(args)
				}
				if blocked {
					return nil, errors.New("installation failed")
				}
				installed = true
				write("usr/bin/unattended-upgrade", "", 0755)
			}
		case "systemctl":
			switch strings.Join(args, " ") {
			case "enable --now apt-daily.timer apt-daily-upgrade.timer":
				timers = true
			case "show --property=ActiveState,UnitFileState apt-daily.timer apt-daily-upgrade.timer":
				if timers {
					return []byte(strings.Repeat("ActiveState=active\nUnitFileState=enabled\n\n", 2)), nil
				}
			default:
				t.Fatal(args)
			}
		default:
			t.Fatal(name, args)
		}
		return nil, nil
	}}
	step := func(string) error { return nil }
	ctx := context.Background()
	status, err := m.UnattendedStatus(ctx)
	if err != nil || status.Enabled || status.LastRun != nil || installed || timers {
		t.Fatal(status, err)
	}
	if err = m.SetUnattended(ctx, true, "Luna", step); err == nil || timers {
		t.Fatal("failed package setup must not enable upgrades")
	}
	blocked = false
	if err = m.SetUnattended(ctx, true, "Luna", step); err != nil || !installed || !timers {
		t.Fatal(installed, timers, err)
	}
	policy, _ := os.ReadFile(config)
	if !strings.Contains(string(policy), "codename=trixie-security,label=Debian-Security") || !strings.Contains(string(policy), "linux-image-") {
		t.Fatal(string(policy))
	}
	timers = false
	status, err = m.UnattendedStatus(ctx)
	if err != nil || !status.Enabled || status.Active {
		t.Fatal("inactive timers", status, err)
	}
	timers = true
	if err = m.SetUnattended(ctx, false, "Luna", step); err != nil || !timers || !installed {
		t.Fatal(err)
	}
	policy, _ = os.ReadFile(config)
	if string(policy) != unattendedOff {
		t.Fatal(string(policy))
	}
}

func TestUnattendedLastSuccessfulRun(t *testing.T) {
	m := Maintainer{Root: t.TempDir(), Run: func(context.Context, string, ...string) ([]byte, error) {
		return []byte("Upgrade='0'"), nil
	}}
	write := func(name, data string) string {
		t.Helper()
		path := filepath.Join(m.Root, name)
		if err := atomicfile.Write(path, []byte(data), 0644); err != nil {
			t.Fatal(err)
		}
		return path
	}
	last := time.Date(2026, 12, 16, 6, 35, 0, 0, time.Local)
	stamp := write("var/lib/apt/periodic/upgrade-stamp", "")
	if err := os.Chtimes(stamp, last, last); err != nil {
		t.Fatal(err)
	}
	check := func(want int) {
		t.Helper()
		s, err := m.UnattendedStatus(context.Background())
		if err != nil || s.LastRun == nil || !s.LastRun.Equal(last) || s.Enabled {
			t.Fatal(s, err)
		}
		if want < 0 && s.Updated != nil || want >= 0 && (s.Updated == nil || *s.Updated != want) {
			t.Fatalf("unexpected count %v, want %d", s.Updated, want)
		}
	}
	check(-1)
	const log = "var/log/unattended-upgrades/unattended-upgrades.log"
	const start = "2026-12-16 06:30:01,342 INFO Starting unattended upgrades script\n"
	write(log, start+"2026-12-16 06:34:59,081 INFO No packages found that can be upgraded unattended and no pending auto-removals\n")
	check(0)
	write(log, "2026-12-16 06:30:01,342 INFO Démarrage du script de mise à niveau automatique\n2026-12-16 06:34:59,081 INFO Aucun paquet à mettre à niveau automatiquement ni à supprimer automatiquement\n")
	check(0)
	write(log, start+"2026-12-16 07:00:00,000 INFO Starting unattended upgrades script\n")
	check(-1)
	entry := func(command, at, extra string) string {
		return "Start-Date: 2026-12-16  " + at + "\nCommandline: " + command + "\nUpgrade: a:arm64 (1, 2), b:arm64 (2, 3)\nInstall: c:arm64 (1, automatic)\n" + extra + "End-Date: 2026-12-16  " + at + "\n\n"
	}
	const uu = "/usr/bin/unattended-upgrade"
	var archived bytes.Buffer
	z := gzip.NewWriter(&archived)
	z.Write([]byte(entry(uu, "03:01:00", "") + entry(uu, "06:31:00", "")))
	z.Close()
	write("var/log/apt/history.log.1.gz", archived.String())
	write("var/log/apt/history.log", entry("apt-get upgrade", "06:31:01", "")+entry(uu, "06:32:00", "Error: interrupted\n")+entry("unattended-upgrade", "06:34:00", "")+entry(uu, "07:01:00", ""))
	check(4)
}

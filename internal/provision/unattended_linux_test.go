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

	"github.com/jeedom/jeehost/internal/atomicfile"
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
				if strings.Join(args[len(args)-2:], " ") != "needrestart unattended-upgrades" {
					t.Fatal(args)
				}
				if blocked {
					return nil, errors.New("installation failed")
				}
				installed = true
				write("usr/bin/unattended-upgrade", "", 0755)
			}
		case "systemd-id128":
			return []byte("00000001000000020000000000000000"), nil
		case "systemctl":
			switch strings.Join(args, " ") {
			case "daemon-reload", "try-restart apt-daily-upgrade.timer":
				return nil, nil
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
	if err != nil || status.Frequency != "monthly" || status.Enabled || status.LastRun != nil || installed || timers {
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
	if err != nil || !status.Enabled || status.Active || status.Frequency != "monthly" {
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

func TestUnattendedAlerts(t *testing.T) {
	enabled := true
	m := Maintainer{Root: t.TempDir(), Run: func(_ context.Context, name string, args ...string) ([]byte, error) {
		if name != "apt-config" {
			t.Fatal(name, args)
		}
		if enabled {
			return []byte("Upgrade='1'\nLists='1'"), nil
		}
		return []byte("Upgrade='0'"), nil
	}}
	now := time.Now()
	stamp := func(file string, when time.Time) {
		t.Helper()
		path := filepath.Join(m.Root, file)
		if err := atomicfile.Write(path, nil, 0644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, when, when); err != nil {
			t.Fatal(err)
		}
	}
	check := func(lists, run, reboot bool) UnattendedStatus {
		t.Helper()
		s, err := m.UnattendedHealth(context.Background())
		if err != nil || s.ListsOverdue != lists || s.RunOverdue != run || s.RebootRequired != reboot {
			t.Fatal(s, err)
		}
		return s
	}
	const factory = "etc/apt/apt.conf.d/99zz-jeedom-security-upgrades"
	const lists = "var/lib/apt/periodic/update-stamp"
	const run = "var/lib/apt/periodic/upgrade-stamp"
	daily := now.AddDate(0, 0, -3)
	stamp(factory, daily.Add(time.Minute))
	check(false, false, false)
	stamp(factory, daily)
	if s := check(true, true, false); s.Frequency != "daily" {
		t.Fatal("legacy image", s)
	}
	stamp("var/lib/jeehost-image/prepared", now)
	check(false, false, false)
	stamp(unattendedConfig, now)
	stamp(lists, daily)
	stamp(run, now)
	if s := check(true, false, false); s.LastUpdate == nil || !s.LastUpdate.Equal(daily) {
		t.Fatal(s)
	}
	stamp(lists, now)
	stamp(run, daily)
	stamp("var/run/reboot-required", now)
	check(false, true, true)
	enabled = false
	check(false, false, true)
	enabled = true
	stamp(run, now)
	check(false, false, true)

	image := filepath.Join(m.Root, "usr/share/jeehost-image/image.json")
	for _, tc := range []struct {
		frequency string
		ageDays   int
		overdue   bool
	}{
		{"daily", 2, false}, {"daily", 3, true},
		{"weekly", 20, false}, {"weekly", 21, true},
		{"monthly", 88, false}, {"monthly", 93, true},
	} {
		if err := atomicfile.WriteJSON(image, map[string]string{"platform": "linux/arm64", "unattended_frequency": tc.frequency}); err != nil {
			t.Fatal(err)
		}
		stamp(lists, daily)
		stamp(run, now.AddDate(0, 0, -tc.ageDays))
		if s := check(true, tc.overdue, true); s.Frequency != tc.frequency {
			t.Fatal(tc, s)
		}
	}
	for _, data := range []string{`{}`, `{"unattended_frequency":"other"}`, `{"unattended_frequency":"monthly"`} {
		if err := atomicfile.Write(image, []byte(data), 0644); err != nil {
			t.Fatal(err)
		}
		stamp(run, daily)
		if s := check(true, true, true); s.Frequency != "daily" {
			t.Fatal(data, s)
		}
	}
}

func TestUnattendedMonthlyDeadline(t *testing.T) {
	for _, tc := range []struct{ last, want string }{
		{"2026-02-28", "2026-05-28"},
		{"2026-07-01", "2026-10-01"},
		{"2026-11-30", "2027-02-28"},
		{"2027-11-30", "2028-02-29"},
	} {
		last, err := time.Parse(time.DateOnly, tc.last)
		if err != nil {
			t.Fatal(err)
		}
		got := unattendedDeadline(last.Add(8*time.Hour), "monthly")
		if got.Format(time.DateOnly) != tc.want || got.Hour() != 8 {
			t.Fatal(tc, got)
		}
	}
}

func TestPendingRestartBatchOnly(t *testing.T) {
	var output string
	m := Maintainer{Root: t.TempDir(), Run: func(_ context.Context, name string, args ...string) ([]byte, error) {
		if name != "/usr/sbin/needrestart" || len(args) != 1 || args[0] != "-b" {
			t.Fatal(name, args)
		}
		return []byte(output), nil
	}}
	for line, want := range map[string]bool{
		"NEEDRESTART-KSTA: 0": false, "NEEDRESTART-KSTA: 1": false,
		"NEEDRESTART-KSTA: 2": true, "NEEDRESTART-KSTA: 3": true,
		"NEEDRESTART-UCSTA: 2": true, "NEEDRESTART-SVC: apache2.service": true,
		"NEEDRESTART-SESS: demo": true, "NEEDRESTART-CONT: container": false,
	} {
		output = "NEEDRESTART-VER: 3.11\n" + line + "\n"
		if pending, err := m.PendingRestart(context.Background()); err != nil || pending != want {
			t.Fatal(line, pending, err)
		}
	}
}

func TestInstallRestartCheckPreservesPolicy(t *testing.T) {
	root := t.TempDir()
	policy := filepath.Join(root, unattendedConfig)
	for path, data := range map[string]string{
		"etc/os-release": "ID=debian\nVERSION_ID=13\n", unattendedConfig: "existing policy",
	} {
		if err := atomicfile.Write(filepath.Join(root, path), []byte(data), 0644); err != nil {
			t.Fatal(err)
		}
	}
	installed := false
	m := Maintainer{Root: root, Run: func(_ context.Context, name string, args ...string) ([]byte, error) {
		switch name {
		case "apt-config":
			return []byte("Upgrade='1'\nLists='1'"), nil
		case "dpkg-query":
			return []byte("unattended-upgrades\tinstalled\n"), nil
		case "apt-cache":
			return []byte("release o=Debian,n=trixie"), nil
		case "apt-get":
			if args[len(args)-1] == "update" {
				return nil, nil
			}
			if strings.Join(args[len(args)-2:], " ") != "install needrestart" {
				t.Fatal(args)
			}
			installed = installed || strings.Contains(strings.Join(args, " "), "--yes")
			return nil, nil
		}
		t.Fatal(name, args)
		return nil, nil
	}}
	if err := m.InstallRestartCheck(context.Background(), func(string) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(policy); err != nil || string(data) != "existing policy" || !installed {
		t.Fatal(err, string(data), installed)
	}
}

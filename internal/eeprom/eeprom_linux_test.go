package eeprom

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jeedom/jeehost/internal/atomicfile"
	"github.com/jeedom/jeehost/internal/lock"
	"github.com/jeedom/jeehost/internal/tasks"
)

type commandExit int

func (e commandExit) Error() string { return fmt.Sprintf("exit %d", e) }
func (e commandExit) ExitCode() int { return int(e) }

type fakeCommands struct {
	usbCurrent, usbLatest               string
	t                                   *testing.T
	m                                   *Manager
	current, latest                     int64
	candidate, holds, config            string
	aptError, applyError, unknown, json bool
	updates, prepares, upgrades, checks int
	onUpgrade                           func()
}

func write(t *testing.T, root, path, value string) {
	t.Helper()
	p := filepath.Join(root, path)
	if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(value), 0600); err != nil {
		t.Fatal(err)
	}
}
func fixture(t *testing.T) (*Manager, *fakeCommands) {
	t.Helper()
	root := t.TempDir()
	tasks := tasks.New(filepath.Join(root, "state"), filepath.Join(root, "run"))
	m := New(tasks)
	m.Root = root
	m.LookPath = func(string) (string, error) { return "/usr/bin/rpi-eeprom-update", nil }
	write(t, root, "sys/firmware/devicetree/base/model", "Raspberry Pi 5 Model B Rev 1.0\x00")
	write(t, root, "sys/firmware/devicetree/base/compatible", "raspberrypi,5-model-b\x00brcm,bcm2712\x00")
	write(t, root, "etc/os-release", "ID=debian\nVERSION_ID=13\n")
	write(t, root, "boot/firmware/config.txt", "[all]\n")
	write(t, root, "proc/sys/kernel/random/boot_id", "boot-a")
	os.MkdirAll(filepath.Join(root, "run/systemd/system"), 0755)
	f := &fakeCommands{t: t, m: m, current: 1700000000, latest: 1700000000, candidate: "1", config: "[all]\nBOOT_UART=0\nBOOT_ORDER=0xf461\n", json: true}
	m.Run = f.run
	return m, f
}
func (f *fakeCommands) stage() {
	if f.usbCurrent != "" && f.latest == f.current {
		write(f.t, f.m.Root, "boot/firmware/vl805.bin", "usb firmware")
		write(f.t, f.m.Root, "boot/firmware/vl805.sig", "digest")
		return
	}
	write(f.t, f.m.Root, "boot/firmware/pieeprom.upd", fmt.Sprintf("binary\x00BUILD_TIMESTAMP=%d\x00", f.latest))
	write(f.t, f.m.Root, "boot/firmware/pieeprom.sig", "digest")
}
func (f *fakeCommands) run(ctx context.Context, name string, args ...string) ([]byte, error) {
	if _, ok := ctx.Deadline(); !ok {
		f.t.Fatal("command without deadline", name, args)
	}
	deferred := false
	if name == "env" {
		if len(args) < 2 || args[0] != "RPI_EEPROM_IMMEDIATE_UPDATE=0" {
			f.t.Fatal("unsafe environment", args)
		}
		deferred = true
		name, args = args[1], args[2:]
	}
	joined := strings.Join(args, " ")
	switch name {
	case "rpi-eeprom-update":
		if joined == "-h" {
			h := "-m Write status to file\n"
			if f.json {
				h += "-j JSON output\n"
			}
			return []byte(h), nil
		}
		if joined == "-a" {
			if !deferred {
				f.t.Fatal("immediate flash risk")
			}
			f.prepares++
			if f.applyError {
				return nil, commandExit(2)
			}
			f.stage()
			return nil, nil
		}
		if len(args) >= 2 && args[0] == "-m" {
			f.checks++
			exit := "EXIT_SUCCESS"
			var err error
			if f.latest > f.current || (machineResult{USBCurrent: f.usbCurrent, USBLatest: f.usbLatest, USBEeprom: f.usbCurrent != ""}).usbUpdate() {
				exit = "EXIT_UPDATE_REQUIRED"
				err = commandExit(1)
			}
			current := f.current
			if f.unknown {
				current = 0
			}
			var data []byte
			if f.json {
				data, _ = json.Marshal(machineResult{Exit: exit, Current: current, Latest: f.latest, USBCurrent: f.usbCurrent, USBLatest: f.usbLatest, USBEeprom: f.usbCurrent != ""})
			} else {
				data = []byte(fmt.Sprintf("EXITCODE=\"%s\"\nBOOTLOADER_CURRENT=%d\nBOOTLOADER_LATEST=%d\n", exit, current, f.latest))
			}
			if e := os.WriteFile(args[1], data, 0600); e != nil {
				f.t.Fatal(e)
			}
			return []byte("RELEASE: default (/lib/firmware/raspberrypi/bootloader-2712/default)"), err
		}
	case "rpi-eeprom-config":
		return []byte(f.config), nil
	case "systemctl":
		if joined == "is-enabled rpi-eeprom-update.service" {
			return []byte("enabled"), nil
		}
		if strings.HasPrefix(joined, "show ") {
			return []byte("ActiveState=inactive\nSubState=dead\n"), nil
		}
		if joined == "daemon-reload" {
			return nil, nil
		}
	case "findmnt":
		return []byte("/boot/firmware vfat rw,relatime"), nil
	case "apt-get":
		if !deferred {
			f.t.Fatal("APT firmware scripts not constrained")
		}
		if strings.HasSuffix(joined, " update") {
			f.updates++
			if f.aptError {
				return nil, errors.New("offline")
			}
			return nil, nil
		}
		if strings.Contains(joined, "--simulate") {
			return []byte("Inst rpi-eeprom [1] (2 RaspberryPi:13/stable [all])\n"), nil
		}
		if strings.Contains(joined, "--only-upgrade install rpi-eeprom") {
			f.upgrades++
			f.candidate = "1"
			if f.onUpgrade != nil {
				f.onUpgrade()
			}
			return nil, nil
		}
	case "apt-cache":
		if joined == "policy" {
			return []byte("release o=Debian,n=trixie\n"), nil
		}
		return []byte("rpi-eeprom:\n Installed: 1\n Candidate: " + f.candidate + "\n"), nil
	case "apt-mark":
		return []byte(f.holds), nil
	case "dpkg-query":
		return []byte("installed\t2\n"), nil
	case "dpkg":
		return nil, nil
	}
	f.t.Fatalf("unexpected command %s %v", name, args)
	return nil, errors.New("unexpected")
}
func run(t *testing.T, m *Manager, apply bool) error {
	t.Helper()
	_, err := m.Tasks.Run(context.Background(), "eeprom-test", m.Work(apply))
	return err
}
func TestHardwareAndToolStates(t *testing.T) {
	for _, scenario := range []string{"not-pi", "incompatible", "no-systemd", "tool-missing", "unknown", "check-failed"} {
		t.Run(scenario, func(t *testing.T) {
			m, f := fixture(t)
			want := "failed"
			switch scenario {
			case "not-pi":
				write(t, m.Root, "sys/firmware/devicetree/base/model", "ARM64 generic")
				if m.Snapshot() != nil {
					t.Fatal("function visible on generic ARM")
				}
			case "incompatible":
				write(t, m.Root, "sys/firmware/devicetree/base/model", "Raspberry Pi 3 Model B")
				want = "unsupported"
			case "no-systemd":
				os.RemoveAll(m.path("run/systemd"))
				want = "unsupported"
			case "tool-missing":
				m.LookPath = func(string) (string, error) { return "", os.ErrNotExist }
				want = "tool_missing"
			case "unknown":
				f.unknown = true
				want = "unknown"
			case "check-failed":
				m.Run = func(context.Context, string, ...string) ([]byte, error) { return nil, commandExit(2) }
			}
			if err := run(t, m, false); err == nil {
				t.Fatal("failure hidden")
			}
			if scenario != "not-pi" && m.Snapshot().Status != want {
				t.Fatal(m.Snapshot())
			}
			if f.prepares != 0 || f.upgrades != 0 {
				t.Fatal("read mutated firmware")
			}
		})
	}
}
func TestCheckStatesAndStructuredFormats(t *testing.T) {
	for _, scenario := range []string{"current", "available", "package", "stale", "legacy"} {
		t.Run(scenario, func(t *testing.T) {
			m, f := fixture(t)
			want := "current"
			switch scenario {
			case "available":
				f.latest = 1800000000
				want = "available"
			case "package":
				f.candidate = "2"
				want = "available"
			case "stale":
				f.aptError = true
				want = "unknown"
			case "legacy":
				f.json = false
			}
			if err := run(t, m, false); err != nil {
				t.Fatal(err)
			}
			s := m.Snapshot()
			if s.Status != want || s.Current != f.current || s.Available != f.latest || s.Channel != "default" {
				t.Fatal(s)
			}
			if scenario == "stale" && (!s.Stale || s.Package.Error == "") {
				t.Fatal("repository failure hidden", s)
			}
			if f.prepares != 0 || f.upgrades != 0 {
				t.Fatal("check prepared firmware")
			}
		})
	}
}
func TestProtectionPreventsPreparation(t *testing.T) {
	for _, scenario := range []string{"freeze", "held", "immediate", "downgrade", "hardware-check", "hook", "dynamic"} {
		t.Run(scenario, func(t *testing.T) {
			m, f := fixture(t)
			f.latest = 1800000000
			switch scenario {
			case "freeze":
				f.config += "FREEZE_VERSION=1\n"
			case "held":
				f.holds = "rpi-eeprom\n"
			case "immediate":
				write(t, m.Root, "etc/default/rpi-eeprom-update", "RPI_EEPROM_IMMEDIATE_UPDATE=1\n")
			case "downgrade":
				write(t, m.Root, "etc/default/rpi-eeprom-update", "RPI_EEPROM_ALLOW_DOWNGRADE=1\n")
			case "hardware-check":
				write(t, m.Root, "etc/default/rpi-eeprom-update", "STRICT_MIN_VER_CHECK=0\n")
			case "hook":
				write(t, m.Root, "etc/default/rpi-eeprom-update", "EEPROM_CONFIG_HOOK=/root/hook\n")
			case "dynamic":
				write(t, m.Root, "etc/default/rpi-eeprom-update", "FIRMWARE_RELEASE_STATUS=$(unsafe)\n")
			}
			if err := run(t, m, true); err == nil {
				t.Fatal("protection bypassed")
			}
			if f.prepares != 0 || f.upgrades != 0 {
				t.Fatal("protected host modified")
			}
			if m.Snapshot().Status == "current" {
				t.Fatal("protection shown as current")
			}
		})
	}
}
func TestPrepareAndVerifyAfterReboot(t *testing.T) {
	for _, scenario := range []string{"success", "failed-reboot", "restart-only", "external", "package-postinst"} {
		t.Run(scenario, func(t *testing.T) {
			m, f := fixture(t)
			f.latest = 1800000000
			if scenario == "external" {
				f.stage()
				if err := run(t, m, false); err != nil {
					t.Fatal(err)
				}
			} else {
				if scenario == "package-postinst" {
					f.candidate = "2"
					f.onUpgrade = f.stage
				}
				if err := run(t, m, true); err != nil {
					t.Fatal(err)
				}
			}
			s := m.Snapshot()
			if s.Status != "reboot_required" || !s.RebootRequired || s.Plan.Target != f.latest {
				t.Fatal(s)
			}
			if scenario == "package-postinst" && f.prepares != 0 {
				t.Fatal("prepared twice after postinst")
			}
			if err := run(t, m, true); err == nil {
				t.Fatal("prepared update overwritten")
			}
			prepares := f.prepares
			if scenario == "restart-only" {
				if err := run(t, m, false); err != nil {
					t.Fatal(err)
				}
				if m.Snapshot().Status != "reboot_required" {
					t.Fatal("service restart confused with reboot")
				}
				return
			}
			os.Remove(m.path("boot/firmware/pieeprom.upd"))
			os.Remove(m.path("boot/firmware/pieeprom.sig"))
			write(t, m.Root, "proc/sys/kernel/random/boot_id", "boot-b")
			if scenario != "failed-reboot" {
				f.current = f.latest
			}
			err := run(t, m, false)
			s = m.Snapshot()
			if scenario == "failed-reboot" {
				if err == nil || s.Status != "failed" {
					t.Fatal("false reboot success", s, err)
				}
			} else if err != nil || s.Status != "verified" || s.Plan != nil || s.RebootRequired {
				t.Fatal(s, err)
			}
			if f.prepares != prepares {
				t.Fatal("verification prepared again")
			}
		})
	}
}
func TestPrepareFailureAndExplicitRetry(t *testing.T) {
	m, f := fixture(t)
	f.latest = 1800000000
	f.applyError = true
	if err := run(t, m, true); err == nil || m.Snapshot().Status != "failed" {
		t.Fatal(err, m.Snapshot())
	}
	f.applyError = false
	if err := run(t, m, false); err == nil {
		t.Fatal("interrupted intent hidden")
	}
	if err := run(t, m, true); err != nil {
		t.Fatal(err)
	}
}
func TestBackgroundCadenceAndCommonLock(t *testing.T) {
	m, f := fixture(t)
	l, err := lock.Acquire(m.Tasks.LockPath)
	if err != nil {
		t.Fatal(err)
	}
	if err = m.Tick(context.Background(), true); !errors.Is(err, lock.ErrBusy) {
		t.Fatal(err)
	}
	if f.checks != 0 {
		t.Fatal("concurrent check")
	}
	l.Close()
	if err = m.Tick(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	m.Tasks.Wait()
	checks, updates := f.checks, f.updates
	if err = m.Tick(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	m.Tasks.Wait()
	if f.checks != checks {
		t.Fatal("checked before 24h")
	}
	// Service restart rechecks active hardware but retains fresh APT metadata.
	if err = m.Tick(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	m.Tasks.Wait()
	if f.updates != updates {
		t.Fatal("APT repeated within 24h")
	}
	now := m.Now()
	m.Now = func() time.Time { return now.Add(25 * time.Hour) }
	if err = m.Tick(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	m.Tasks.Wait()
	if f.updates != updates+1 {
		t.Fatal("daily check missing")
	}
}
func TestCorruptStateIsNotDiscarded(t *testing.T) {
	m, f := fixture(t)
	write(t, m.Root, "state/eeprom.json", "{broken")
	before, _ := os.ReadFile(m.StatePath)
	_ = run(t, m, true)
	after, _ := os.ReadFile(m.StatePath)
	if string(before) != string(after) || f.prepares != 0 {
		t.Fatal("corrupt intent discarded")
	}
}
func TestPendingUnknownDoesNotClaimVerified(t *testing.T) {
	m, f := fixture(t)
	write(t, m.Root, "run/rpi-eeprom-update-pending", "immediate")
	if err := run(t, m, false); err != nil {
		t.Fatal(err)
	}
	if m.Snapshot().Status != "reboot_required" {
		t.Fatal(m.Snapshot())
	}
	os.Remove(m.path("run/rpi-eeprom-update-pending"))
	write(t, m.Root, "proc/sys/kernel/random/boot_id", "boot-b")
	if err := run(t, m, false); err == nil {
		t.Fatal("unknown target claimed verified")
	}
	if f.prepares != 0 {
		t.Fatal("external update overwritten")
	}
}
func TestInterruptedIntentCanBeRead(t *testing.T) {
	m, _ := fixture(t)
	atomicfile.WriteJSON(m.StatePath, Status{Model: "Raspberry Pi 5", Status: "preparing", Plan: &Plan{BootID: "boot-a", Before: 1, Target: 2}})
	if err := run(t, m, false); err == nil {
		t.Fatal("incomplete intent hidden")
	}
}

func TestSystemServiceGuardAndInterruptedRecovery(t *testing.T) {
	m, f := fixture(t)
	f.candidate = "2"
	f.latest = 1800000000
	f.onUpgrade = func() {
		target, err := os.Readlink(m.path(guardPath))
		if err != nil || target != "/dev/null" {
			t.Fatal("APT service not guarded", target, err)
		}
	}
	if err := run(t, m, true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(m.path(guardPath)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("temporary mask retained", err)
	}
	// Recreate the exact durable guard left by a killed process, not an admin mask.
	s := m.Snapshot()
	s.ServiceGuard = true
	if err := atomicfile.WriteJSON(m.StatePath, s); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/dev/null", m.path(guardPath)); err != nil {
		t.Fatal(err)
	}
	if err := run(t, m, false); err != nil {
		t.Fatal(err)
	}
	if m.Snapshot().ServiceGuard {
		t.Fatal("guard not reconciled")
	}
	if _, err := os.Lstat(m.path(guardPath)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("interrupted mask retained")
	}
}
func TestHostServiceProtectionAndUnsupportedBoot(t *testing.T) {
	for _, scenario := range []string{"masked", "running", "unknown-unit-state", "custom-unit", "readonly-boot"} {
		t.Run(scenario, func(t *testing.T) {
			m, f := fixture(t)
			f.latest = 1800000000
			base := m.Run
			m.Run = func(ctx context.Context, name string, args ...string) ([]byte, error) {
				joined := strings.Join(args, " ")
				if name == "systemctl" {
					if scenario == "masked" && strings.HasPrefix(joined, "is-enabled") {
						return []byte("masked"), commandExit(1)
					}
					if strings.HasPrefix(joined, "show") {
						if scenario == "running" {
							return []byte("ActiveState=activating\nSubState=running"), nil
						}
						if scenario == "unknown-unit-state" {
							return []byte("something else"), nil
						}
					}
				}
				if scenario == "readonly-boot" && name == "findmnt" {
					return []byte("/boot/firmware vfat ro,relatime"), nil
				}
				return base(ctx, name, args...)
			}
			if scenario == "custom-unit" {
				write(t, m.Root, "etc/systemd/system/"+updateUnit, "[Service]\nExecStart=custom\n")
			}
			if err := run(t, m, true); err == nil {
				t.Fatal("incompatible environment accepted")
			}
			if f.prepares != 0 || f.upgrades != 0 {
				t.Fatal("protected host mutated")
			}
		})
	}
}
func TestStagedBootConfigurationMustBePreserved(t *testing.T) {
	m, f := fixture(t)
	f.latest = 1800000000
	base := m.Run
	m.Run = func(ctx context.Context, name string, args ...string) ([]byte, error) {
		if name == "rpi-eeprom-config" && len(args) > 0 {
			return []byte("[all]\nBOOT_UART=0\nBOOT_ORDER=0xf1\n"), nil
		}
		return base(ctx, name, args...)
	}
	if err := run(t, m, true); err == nil {
		t.Fatal("boot order change accepted")
	}
	if m.Snapshot().Status != "failed" || !m.Snapshot().RebootRequired {
		t.Fatal("staged configuration failure hidden", m.Snapshot())
	}
}
func TestVL805OnlyUpdateIsNotReportedCurrent(t *testing.T) {
	m, f := fixture(t)
	f.usbCurrent = "00013701"
	f.usbLatest = "000138a1"
	if err := run(t, m, false); err != nil {
		t.Fatal(err)
	}
	if m.Snapshot().Status != "available" {
		t.Fatal("USB EEPROM update hidden", m.Snapshot())
	}
	if err := run(t, m, true); err != nil {
		t.Fatal(err)
	}
	if m.Snapshot().Plan.USBTarget != f.usbLatest {
		t.Fatal(m.Snapshot())
	}
	os.Remove(m.path("boot/firmware/vl805.bin"))
	os.Remove(m.path("boot/firmware/vl805.sig"))
	write(t, m.Root, "proc/sys/kernel/random/boot_id", "boot-b")
	f.usbCurrent = f.usbLatest
	if err := run(t, m, false); err != nil || m.Snapshot().Status != "verified" {
		t.Fatal(m.Snapshot(), err)
	}
}
func TestBackgroundStopsOnCancellation(t *testing.T) {
	m, f := fixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	m.Blocked = func() bool { return true }
	m.RunChecks(ctx, nil)
	if f.checks != 0 {
		t.Fatal("cancelled run started work")
	}
}

func TestReportOmitsPrivatePlanAndMarksExpiredCurrent(t *testing.T) {
	m, _ := fixture(t)
	s := Status{Status: "current", CheckedAt: time.Now().Add(-25 * time.Hour), Plan: &Plan{Config: map[string]string{"secret": "private"}}}
	if err := atomicfile.WriteJSON(m.StatePath, s); err != nil {
		t.Fatal(err)
	}
	r := m.Report()
	if r.Status != "stale" || r.Plan.Config != nil {
		t.Fatal(r)
	}
	if m.Snapshot().Plan.Config["secret"] != "private" {
		t.Fatal("report mutated persisted plan")
	}
}

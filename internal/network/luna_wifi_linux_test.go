package network

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/jeedom/jeehost/internal/atomicfile"
	"github.com/jeedom/jeehost/internal/lock"
	"golang.org/x/sys/unix"
)

const chipID = "mmc0:0001:1"

type wifiFake struct {
	log, enabled, profiles string
	states                 map[string]string
	calls                  []string
}

func (f *wifiFake) run(_ context.Context, cmd string, args ...string) (string, error) {
	s := strings.Join(args, " ")
	f.calls = append(f.calls, cmd+" "+s)
	switch {
	case cmd == "journalctl" && strings.Contains(s, "--dmesg") && strings.Contains(s, "--lines=300"):
		return f.log, nil
	case strings.HasSuffix(s, "radio wifi"):
		return f.enabled, nil
	case strings.Contains(s, "--fields GENERAL.STATE device show"):
		return "GENERAL.STATE:" + f.states[args[len(args)-1]], nil
	case strings.Contains(s, "UUID,TYPE,AUTOCONNECT,DEVICE,FILENAME"):
		return f.profiles, nil
	case strings.Contains(s, "--fields 802-11-wireless.mode,"):
		return profileReply(args[8], map[string]string{"802-11-wireless.mode": "infrastructure", "connection.interface-name": "wlan0"}), nil
	case strings.Contains(s, "connection up uuid"):
		return "", nil
	}
	return "", errors.New("commande inattendue")
}

func wifiFixture(t *testing.T, driver string) (*Manager, *wifiFake, string) {
	t.Helper()
	m, _ := fixture(t)
	f := &wifiFake{enabled: "enabled", states: map[string]string{"wlan0": "30 (disconnected)", "wlan1": "30 (disconnected)"}}
	m.Run = f.run
	m.IsLuna = func() bool { return true }
	dir := "/sys/bus/sdio/drivers/" + driver + "/"
	for _, file := range []string{"bind", "unbind", chipID + "/net/wlan0/ifindex", chipID + "/net/wlan1/ifindex"} {
		writeFixture(t, m, dir+file, "")
	}
	return m, f, dir
}

func kernelMessage(t *testing.T, age time.Duration, message string) string {
	t.Helper()
	var ts unix.Timespec
	if err := unix.ClockGettime(unix.CLOCK_MONOTONIC, &ts); err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf(`{"__MONOTONIC_TIMESTAMP":"%d","MESSAGE":%q}`, (time.Duration(ts.Nano()) - age).Microseconds(), message)
}

func TestLunaWifiNewPowerFailureOnBothImages(t *testing.T) {
	for driver, trace := range map[string]string{
		"rtl8821cs":    "PC is at rtl8821c_power_on+0x34/0x50",
		"rtw88_8821cs": "rtw88_8821cs " + chipID + ": mac power on failed",
	} {
		t.Run(driver, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m, f, dir := wifiFixture(t, driver)
				var w lunaWifiMonitor
				f.log = kernelMessage(t, time.Second, trace)
				w.tick(t.Context(), m)
				w.tick(t.Context(), m)
				if len(f.calls) != 1 {
					t.Fatal(f.calls)
				}
				time.Sleep(wifiCheckInterval)
				w.tick(t.Context(), m)
				if len(f.calls) != 2 {
					t.Fatal("trace inchangée", f.calls)
				}
				f.log = kernelMessage(t, 0, trace)
				f.profiles = oldUUID + ":wifi:no::/disabled\n22222222-2222-4222-8222-222222222222:wifi:yes:wlan3:/active\n33333333-3333-4333-8333-333333333333:wifi:yes::/auto"
				time.Sleep(wifiCheckInterval)
				w.tick(t.Context(), m)
				m.Tasks.Wait()
				tasks, err := m.Tasks.List()
				if err != nil || len(tasks) != 1 || tasks[0].Status != "succeeded" || tasks[0].Kind != "network-luna-wifi" {
					t.Fatal(tasks, err)
				}
				if m.read(dir+"unbind") != chipID || m.read(dir+"bind") != chipID {
					t.Fatal("puce non rechargée")
				}
				calls := strings.Join(f.calls, "\n")
				if strings.Count(calls, "connection up") != 1 || !strings.Contains(calls, "up uuid 33333333-3333-4333-8333-333333333333 ifname wlan0") {
					t.Fatal(calls)
				}
			})
		})
	}
}

func TestLunaWifiNoOtherHardwareOrUnrelatedFailures(t *testing.T) {
	m, f, dir := wifiFixture(t, "rtw88_8821cs")
	var w lunaWifiMonitor
	m.IsLuna = func() bool { return false }
	w.tick(t.Context(), m)
	if len(f.calls) != 0 || m.lunaRadio().id != "" {
		t.Fatal("contrôle hors Luna")
	}
	m.IsLuna = func() bool { return true }
	f.log = strings.Join([]string{
		kernelMessage(t, 0, "rtw88_8821cs mmc1:0001:1: failed to power on mac"),
		kernelMessage(t, 0, "PC is at rtl8821c_power_on+0x1"),
		kernelMessage(t, 0, "rtw88_8821cs "+chipID+": failed to send h2c command"),
		kernelMessage(t, 10*time.Minute, "rtw88_8821cs "+chipID+": failed to power on mac"),
	}, "\n")
	w = lunaWifiMonitor{}
	w.tick(t.Context(), m)
	if w.last != 0 || len(f.calls) != 1 {
		t.Fatal(w, f.calls)
	}
	writeFixture(t, m, dir+"mmc1:0001:1/net/wlan2/ifindex", "")
	if m.lunaRadio().id != "" {
		t.Fatal("puce ambiguë")
	}
}

func TestLunaWifiProtectsConnectionsAndPendingOperations(t *testing.T) {
	for _, tc := range []string{"connected", "activating", "unmanaged", "missing", "disabled", "carrier", "blocked", "setup", "busy", "identity", "race", "corrupt"} {
		t.Run(tc, func(t *testing.T) {
			m, f, dir := wifiFixture(t, "rtl8821cs")
			radio := m.lunaRadio()
			switch tc {
			case "connected":
				f.states["wlan1"] = "100 (connected)"
			case "activating":
				f.states["wlan1"] = "70 (connecting)"
			case "unmanaged":
				f.states["wlan1"] = "10 (unmanaged)"
			case "missing":
				delete(f.states, "wlan1")
			case "disabled":
				f.enabled = "disabled"
			case "carrier":
				writeFixture(t, m, "/sys/class/net/wlan1/carrier", "1")
			case "blocked":
				m.Blocked = func() bool { return true }
			case "setup":
				m.BeforeChange = func(context.Context) error { return errors.New("migration") }
			case "busy":
				l, err := lock.Acquire(m.Tasks.LockPath)
				if err != nil {
					t.Fatal(err)
				}
				defer l.Close()
			case "identity":
				m.IsLuna = func() bool { return false }
			case "race":
				m.Tasks.OnStep = func(string) { f.states["wlan1"] = "100 (connected)" }
			case "corrupt":
				if err := atomicfile.Write(filepath.Join(filepath.Dir(m.Tasks.LockPath), "luna-wifi.json"), []byte("{"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			m.startWifiRecovery(t.Context(), radio, time.Hour)
			m.Tasks.Wait()
			if m.read(dir+"unbind") != "" || m.read(dir+"bind") != "" {
				t.Fatal("coupure inattendue")
			}
			tasks, err := m.Tasks.List()
			if err != nil || tc != "race" && len(tasks) != 0 || tc == "race" && (len(tasks) != 1 || tasks[0].Status != "failed") {
				t.Fatal(tasks, err)
			}
		})
	}
}

func TestLunaWifiLimitsAndLostChip(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, _, dir := wifiFixture(t, "rtl8821cs")
		radio := m.lunaRadio()
		var alerts []string
		m.Diagnostic = func(s string) { alerts = append(alerts, s) }
		m.priority = PriorityReport{CheckedAt: m.Now(), Online: true, Selected: "eth0"}
		for i, at := range []time.Duration{time.Hour, 119 * time.Minute, 2 * time.Hour, 3 * time.Hour, 4 * time.Hour, 5 * time.Hour, 25 * time.Hour} {
			m.startWifiRecovery(t.Context(), radio, at)
			m.Tasks.Wait()
			tasks, err := m.Tasks.List()
			if err != nil || len(tasks) != []int{1, 1, 2, 3, 3, 3, 4}[i] {
				t.Fatal(at, tasks, err)
			}
			if i == 5 {
				if len(alerts) != 1 || !strings.Contains(m.wifiWarning, "Redémarrez") {
					t.Fatal(alerts, m.wifiWarning)
				}
				m.priority.CheckedAt = m.Now()
				if ok, err := m.PrimaryInternet(t.Context()); !ok || err != nil {
					t.Fatal(ok, err)
				}
			}
		}
		if m.wifiWarning != "" {
			t.Fatal(m.wifiWarning)
		}
		m.startWifiRecovery(t.Context(), radio, 26*time.Hour)
		synctest.Wait()
		if err := os.RemoveAll(m.path(dir + chipID)); err != nil {
			t.Fatal(err)
		}
		m.Tasks.Wait()
		if !strings.Contains(m.wifiWarning, "Redémarrez") {
			t.Fatal(m.wifiWarning)
		}
	})
}

func TestLunaWifiShutdownStillRebinds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, _, dir := wifiFixture(t, "rtl8821cs")
		ctx, cancel := context.WithCancel(t.Context())
		m.startWifiRecovery(ctx, m.lunaRadio(), time.Hour)
		synctest.Wait()
		if m.read(dir+"unbind") != chipID || m.read(dir+"bind") != "" {
			t.Fatal("détachement non observé")
		}
		cancel()
		m.Tasks.Wait()
		if m.read(dir+"bind") != chipID {
			t.Fatal("puce laissée détachée")
		}
	})
}

func TestLunaWifiDetectsFailureAfterBind(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, f, _ := wifiFixture(t, "rtw88_8821cs")
		m.Run = func(ctx context.Context, cmd string, args ...string) (string, error) {
			if cmd == "journalctl" {
				return kernelMessage(t, 0, "rtw88_8821cs "+chipID+": failed to power on mac"), nil
			}
			return f.run(ctx, cmd, args...)
		}
		m.startWifiRecovery(t.Context(), m.lunaRadio(), time.Hour)
		m.Tasks.Wait()
		tasks, err := m.Tasks.List()
		if err != nil || len(tasks) != 1 || tasks[0].Status != "failed" || !strings.Contains(m.wifiWarning, "reste en erreur") {
			t.Fatal(tasks, m.wifiWarning, err)
		}
	})
}

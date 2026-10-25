package network

import (
	"context"
	"errors"
	"os"
	"path"
	"strings"
	"testing"
	"time"
)

func TestNetworkSetupTemplatesDoNotBreakManagerDetection(t *testing.T) {
	m, f := setupFixture(t, true)
	f.units["wpa_supplicant@.service"] = unitState{Name: "wpa_supplicant@.service", Load: "loaded", Active: "inactive", Enabled: "disabled"}
	f.units["ifup@.service"] = unitState{Name: "ifup@.service", Load: "loaded", Active: "inactive", Enabled: "static"}
	r := m.SetupStatus(context.Background())
	if !r.Installed || !r.Active || !r.CanInstall || r.RebootRequired || r.Phase == "unavailable" {
		t.Fatal("an uninstantiated template hid the running manager", r)
	}
	setupRun(t, m, true)
	setupStateAt(t, m, "complete")
	if r = m.SetupStatus(context.Background()); !r.Ready || r.RebootRequired {
		t.Fatal(r)
	}
}
func TestNetworkInventorySeparatesEnablementRuntimeAndTemplates(t *testing.T) {
	m, f := setupFixture(t, true)
	f.units["dhcpcd@.service"] = unitState{Name: "dhcpcd@.service", Load: "loaded", Active: "inactive", Enabled: "indirect"}
	f.units["dhcpcd@eth0.service"] = unitState{Name: "dhcpcd@eth0.service", Load: "loaded", Active: "active", Enabled: "enabled"}
	f.units["systemd-networkd.service"] = unitState{Name: "systemd-networkd.service", Load: "loaded", Active: "inactive", Enabled: "disabled"}
	u, e := m.networkUnits(context.Background())
	if e != nil {
		t.Fatal(e)
	}
	if u[nmUnit].Enabled != "enabled" || u[nmUnit].Active != "active" || u["systemd-networkd.service"].Enabled != "disabled" || unitRunning(u["dhcpcd@.service"]) || !unitRunning(u["dhcpcd@eth0.service"]) {
		t.Fatal(u)
	}
	r := m.SetupStatus(context.Background())
	if !r.RebootRequired || r.Ready {
		t.Fatal("running instance was ignored", r)
	}
	for _, call := range f.calls {
		if strings.HasPrefix(call, "systemctl show ") && strings.Contains(call, "@.") {
			t.Fatal("runtime properties requested for unit files", call)
		}
	}
}
func TestNetworkInventoryErrorsStillBlockChanges(t *testing.T) {
	for _, verb := range []string{"list-unit-files", "list-units"} {
		m, _ := setupFixture(t, true)
		run := m.Run
		m.Run = func(ctx context.Context, n string, a ...string) (string, error) {
			if n == "systemctl" && len(a) > 0 && a[0] == verb {
				return "", errors.New("bus unavailable")
			}
			return run(ctx, n, a...)
		}
		r := m.SetupStatus(context.Background())
		if r.Ready || r.CanInstall || r.Phase != "unavailable" {
			t.Fatal("unknown state permitted changes", r)
		}
		if err := m.RequireSetup(context.Background()); err == nil {
			t.Fatal("change allowed while systemd is inaccessible")
		}
	}
}

func TestNetworkInventoryFindsEnablementOfRuntimeOnlyInstance(t *testing.T) {
	m, f := setupFixture(t, true)
	f.units["dhcpcd@.service"] = unitState{Name: "dhcpcd@.service", Load: "loaded", Active: "inactive", Enabled: "disabled"}
	f.units["dhcpcd@eth0.service"] = unitState{Name: "dhcpcd@eth0.service", Load: "loaded", Active: "active", Enabled: "enabled"}
	run := m.Run
	m.Run = func(ctx context.Context, n string, a ...string) (string, error) {
		out, e := run(ctx, n, a...)
		if n == "systemctl" && len(a) > 0 && a[0] == "list-unit-files" {
			lines := []string{}
			for _, line := range strings.Split(out, "\n") {
				if !strings.HasPrefix(line, "dhcpcd@eth0.service ") {
					lines = append(lines, line)
				}
			}
			out = strings.Join(lines, "\n")
		}
		return out, e
	}
	u, e := m.networkUnits(context.Background())
	if e != nil {
		t.Fatal(e)
	}
	if u["dhcpcd@eth0.service"].Enabled != "enabled" || !unitRunning(u["dhcpcd@eth0.service"]) {
		t.Fatal("instance activation cannot be restored", u)
	}
	setupRun(t, m, true)
	setupStateAt(t, m, "awaiting-reboot")
	setupRun(t, m, false)
	if f.units["dhcpcd@eth0.service"].Enabled != "enabled" {
		t.Fatal("instance activation was not restored")
	}
}

func TestNetworkInventoryScopesBothListsWithoutLosingInstances(t *testing.T) {
	m, f := setupFixture(t, true)
	f.units["dhcpcd@eth0.service"] = unitState{Name: "dhcpcd@eth0.service", Load: "loaded", Active: "active", Enabled: "enabled"}
	run := m.Run
	lists := 0
	m.Run = func(ctx context.Context, n string, a ...string) (string, error) {
		if n == "systemctl" && (a[0] == "list-unit-files" || a[0] == "list-units") {
			lists++
			patterns := []string{}
			for _, arg := range a[1:] {
				if !strings.HasPrefix(arg, "--") {
					patterns = append(patterns, arg)
				}
			}
			matches := func(name string) bool {
				for _, pattern := range patterns {
					if matched, err := path.Match(pattern, name); err == nil && matched {
						return true
					}
				}
				return false
			}
			for _, name := range append(append([]string{nmUnit}, legacyUnits...), "dhcpcd@eth0.service", "ifup@eth0.service", "wpa_supplicant@wlan0.service") {
				if !matches(name) {
					t.Fatalf("%s excludes network unit %s", a[0], name)
				}
			}
			for _, name := range []string{"docker.service", "dbus.service", "ssh.service", "unrelated@eth0.service", "systemd-resolved.service", "wpa_supplicant.service"} {
				if matches(name) || len(patterns) == 0 {
					t.Fatalf("%s scans unrelated unit %s", a[0], name)
				}
			}
		}
		return run(ctx, n, a...)
	}
	u, err := m.networkUnits(context.Background())
	if err != nil || lists != 2 || !unitRunning(u[nmUnit]) || !unitRunning(u["dhcpcd@eth0.service"]) {
		t.Fatal(u, lists, err)
	}
}

func TestNetworkInventoryPreservesTimeoutAndCancellation(t *testing.T) {
	for _, cause := range []error{context.DeadlineExceeded, context.Canceled} {
		for _, verb := range []string{"list-unit-files", "list-units", "show"} {
			t.Run(verb+"/"+cause.Error(), func(t *testing.T) {
				m, f := setupFixture(t, true)
				f.units["dhcpcd@eth0.service"] = unitState{Name: "dhcpcd@eth0.service", Load: "loaded", Active: "active", Enabled: ""}
				run := m.Run
				m.Run = func(ctx context.Context, n string, a ...string) (string, error) {
					if n == "systemctl" && a[0] == verb {
						return "", cause
					}
					out, err := run(ctx, n, a...)
					if n == "systemctl" && a[0] == "list-unit-files" {
						out = strings.ReplaceAll(out, "dhcpcd@eth0.service  -\n", "")
					}
					return out, err
				}
				if _, err := m.networkUnits(context.Background()); !errors.Is(err, cause) {
					t.Fatal("inventory lost its failure cause", err)
				}
				r := m.SetupStatus(context.Background())
				if r.Ready || r.CanInstall || !strings.Contains(r.Reason, cause.Error()) {
					t.Fatal("failed inventory permits setup or hides the cause", r)
				}
			})
		}
	}
}

func TestNetworkCommandContextErrorNeverExposesArguments(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, deadline := range []bool{false, true} {
		ctx, cancel := context.WithCancel(context.Background())
		want := context.Canceled
		if deadline {
			cancel()
			ctx, cancel = context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
			want = context.DeadlineExceeded
		}
		cancel() // The process must never start.
		out, err := command(ctx, executable, "private-wifi-key", "private-apn-password")
		if out != "" || !errors.Is(err, want) || strings.Contains(err.Error(), "private-") {
			t.Fatal("context cause lost or secret exposed", out, err)
		}
	}
}

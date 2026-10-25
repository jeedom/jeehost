package network

import (
	"context"
	"errors"
	"strings"
	"testing"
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

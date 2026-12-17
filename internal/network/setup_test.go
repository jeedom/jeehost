package network

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jeedom/jeehost/internal/provision"
)

// Every command and interface address is injected: these tests cannot change
// the host network, install packages, or stop a real service.
type setupHost struct {
	mu                               sync.Mutex
	m                                *Manager
	units                            map[string]unitState
	installed, own, healthy, aptFail bool
	calls                            []string
	now                              time.Time
}

func setupFixture(t *testing.T, existingNM bool) (*Manager, *setupHost) {
	t.Helper()
	m, _ := fixture(t)
	f := &setupHost{m: m, units: map[string]unitState{}, installed: existingNM, own: existingNM, healthy: true, now: time.Now().UTC()}
	for _, n := range append([]string{nmUnit}, legacyUnits...) {
		f.units[n] = unitState{Name: n, Load: "not-found", Active: "inactive"}
	}
	if existingNM {
		f.units[nmUnit] = unitState{Name: nmUnit, Load: "loaded", Active: "active", Enabled: "enabled"}
		writeFixture(t, m, "/etc/NetworkManager/system-connections/existing.nmconnection", "[connection]\nuuid="+oldUUID+"\ntype=ethernet\n")
	}
	m.Run = f.run
	m.Now = func() time.Time { return f.now }
	m.Addresses = func(string) ([]string, error) { return []string{"192.168.1.10/24"}, nil }
	m.Provision = provision.Maintainer{Root: m.Root, Run: func(ctx context.Context, n string, a ...string) ([]byte, error) {
		s, e := f.run(ctx, n, a...)
		return []byte(s), e
	}}
	writeFixture(t, m, "/etc/os-release", "ID=debian\nVERSION_ID=12\n")
	writeFixture(t, m, "/proc/sys/kernel/random/boot_id", oldUUID)
	writeFixture(t, m, "/usr/lib/systemd/system/NetworkManager.service", "[Service]\nExecStart=/usr/sbin/NetworkManager\n")
	writeFixture(t, m, "/etc/resolv.conf", "nameserver 192.168.1.1\n")
	if !existingNM {
		f.units["networking.service"] = unitState{Name: "networking.service", Load: "loaded", Active: "active", Enabled: "enabled"}
		writeFixture(t, m, "/etc/network/interfaces", "auto lo\niface lo inet loopback\nauto eth0\niface eth0 inet dhcp\n")
	}
	return m, f
}
func (f *setupHost) effective(name string) unitState {
	u := f.units[name]
	if u.Name == "" {
		u = unitState{Name: name, Load: "not-found", Active: "inactive"}
	}
	if im, _ := f.m.fileImage("/etc/systemd/system/" + name); im.Kind == "link" && im.Link == "/dev/null" {
		u.Load = "masked"
		u.Enabled = "masked"
	}
	if name == nmUnit && u.Enabled != "masked" {
		if im, _ := f.m.fileImage("/etc/systemd/system/multi-user.target.wants/" + nmUnit); im.Kind == "link" {
			u.Enabled = "enabled"
		}
	}
	return u
}
func (f *setupHost) run(_ context.Context, name string, args ...string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	s := strings.Join(args, " ")
	f.calls = append(f.calls, name+" "+s)
	switch name {
	case "nmcli":
		if !f.installed {
			return "", errors.New("not installed")
		}
		if s == "--version" {
			return "nmcli test", nil
		}
		if strings.Contains(s, "--get-values UUID,TYPE,FILENAME connection show") {
			if im, _ := f.m.fileImage("/etc/NetworkManager/system-connections/existing.nmconnection"); im.Kind == "file" {
				return oldUUID + ":ethernet:/etc/NetworkManager/system-connections/existing.nmconnection", nil
			}
			return "", nil
		}
		if strings.Contains(s, "--get-values CONNECTIONS.AVAILABLE-CONNECTIONS device show eth0") {
			if im, _ := f.m.fileImage("/etc/NetworkManager/system-connections/existing.nmconnection"); im.Kind == "file" {
				return oldUUID + " | existing", nil
			}
			return "", nil
		}
		if strings.Contains(s, "device show eth0") {
			if !f.own || !f.healthy {
				return "GENERAL.STATE:10 (unmanaged)", nil
			}
			uuid := oldUUID
			if state, _ := f.m.loadSetup(); state != nil && len(state.Profiles) > 0 {
				uuid = state.Profiles[0].UUID
			}
			return "GENERAL.STATE:100 (connected)\nGENERAL.CON-UUID:" + uuid + "\nIP4.ADDRESS[1]:192.168.1.10/24\nIP4.GATEWAY:192.168.1.1", nil
		}
		return "", nil
	case "dpkg-query":
		if f.installed {
			return "network-manager\tinstalled\nwpasupplicant\tinstalled\niproute2\tinstalled\n", nil
		}
		return "", nil
	case "apt-cache":
		return "release o=Debian,n=bookworm", nil
	case "apt-get":
		for _, p := range []string{"/etc/systemd/system/NetworkManager.service", nmRuntimeMask} {
			im, _ := f.m.fileImage(p)
			if im.Kind != "link" || im.Link != "/dev/null" {
				return "", fmt.Errorf("APT without mask %s", p)
			}
		}
		if f.aptFail {
			return "", errors.New("APT unavailable")
		}
		if strings.Contains(s, "--yes") {
			f.installed = true
			u := f.units[nmUnit]
			u.Load = "loaded"
			u.Enabled = "disabled"
			f.units[nmUnit] = u
		}
		return "", nil
	case "systemctl":
		switch args[0] {
		case "list-unit-files":
			out := ""
			for n := range f.units {
				u := f.effective(n)
				if u.Load != "not-found" {
					out += n + " " + u.Enabled + " -\n"
				}
			}
			return out, nil
		case "list-units":
			out := ""
			for n, u := range f.units {
				if u.Load != "not-found" && !strings.Contains(n, "@.") {
					out += n + " loaded " + u.Active + " running fake\n"
				}
			}
			return out, nil
		case "show":
			out := ""
			for _, n := range args[3:] {
				if strings.Contains(n, "@.") {
					return "", fmt.Errorf("Unit name %s is missing the instance name", n)
				}
				u := f.effective(n)
				out += "Id=" + n + "\nLoadState=" + u.Load + "\nActiveState=" + u.Active + "\nUnitFileState=" + u.Enabled + "\n\n"
			}
			return out, nil
		case "start", "stop", "disable", "enable":
			n := args[len(args)-1]
			u := f.units[n]
			switch args[0] {
			case "start":
				u.Active = "active"
				if n == nmUnit {
					f.own = true
				}
			case "stop":
				u.Active = "inactive"
			case "disable":
				u.Enabled = "disabled"
			case "enable":
				u.Enabled = "enabled"
			}
			f.units[n] = u
		}
		return "", nil
	}
	return "", nil
}
func setupRun(t *testing.T, m *Manager, install bool) {
	t.Helper()
	w := m.InstallNetworkManagerWork()
	if !install {
		w = m.CancelNetworkManagerWork()
	}
	if _, err := m.Tasks.Run(context.Background(), "network-manager", w); err != nil {
		t.Fatal(err)
	}
}
func setupStateAt(t *testing.T, m *Manager, phase string) *setupState {
	t.Helper()
	s, e := m.loadSetup()
	if e != nil || s == nil || s.Phase != phase {
		t.Fatalf("phase %s: %+v %v", phase, s, e)
	}
	return s
}
func rebootSetup(t *testing.T, m *Manager, f *setupHost) {
	t.Helper()
	writeFixture(t, m, "/proc/sys/kernel/random/boot_id", "22222222-2222-4222-8222-222222222222")
	_ = os.Remove(m.path(nmRuntimeMask))
	for n, u := range f.units {
		u.Active = "inactive"
		f.units[n] = u
	}
	u := f.units[nmUnit]
	u.Active = "active"
	f.units[nmUnit] = u
	f.own = true
}
func setupReconcile(t *testing.T, m *Manager) {
	t.Helper()
	if err := m.ReconcileSetup(context.Background()); err != nil {
		t.Fatal(err)
	}
	m.Tasks.Wait()
}
func TestNetworkSetupRequiresRebootPreservesLiveAndVerifies(t *testing.T) {
	m, f := setupFixture(t, false)
	r := m.SetupStatus(context.Background())
	if !r.CanInstall || !r.RebootRequired || r.Installed {
		t.Fatal(r)
	}
	if len(f.calls) == 0 {
		t.Fatal("missing read-only preview")
	}
	setupRun(t, m, true)
	s := setupStateAt(t, m, "awaiting-reboot")
	if !m.SetupPending() {
		t.Fatal("no guard during reboot")
	}
	for _, n := range legacyUnits {
		im, _ := m.fileImage("/etc/systemd/system/" + n)
		if im.Link != "/dev/null" {
			t.Fatal("unmasked", n)
		}
	}
	for _, call := range f.calls {
		if strings.Contains(call, "systemctl stop") || strings.Contains(call, "--now") || strings.Contains(call, "systemctl start") || strings.HasPrefix(call, "ifdown") {
			t.Fatal("live connection mutated", call)
		}
	}
	im, _ := m.fileImage(nmRuntimeMask)
	if im.Link != "/dev/null" {
		t.Fatal(im)
	}
	im, _ = m.fileImage(m.profilePath(s, s.Profiles[0]))
	if im.Mode != 0600 || !strings.Contains(string(im.Data), "[ipv6]") {
		t.Fatal(im)
	}
	if r = m.SetupStatus(context.Background()); !r.PendingReboot || r.Ready {
		t.Fatal(r)
	}
	rebootSetup(t, m, f)
	setupReconcile(t, m)
	setupStateAt(t, m, "complete")
	if r = m.SetupStatus(context.Background()); !r.Ready || r.RebootRequired {
		t.Fatal(r)
	}
	if m.SetupPending() {
		t.Fatal("still guarded")
	}
}
func TestNetworkSetupWithoutRebootBlocksInactiveCompetitors(t *testing.T) {
	m, f := setupFixture(t, true)
	f.units["systemd-networkd.service"] = unitState{Name: "systemd-networkd.service", Load: "loaded", Active: "inactive", Enabled: "disabled"}
	r := m.SetupStatus(context.Background())
	if !r.CanInstall || r.RebootRequired || r.Ready {
		t.Fatal(r)
	}
	setupRun(t, m, true)
	setupStateAt(t, m, "complete")
	if got := m.read(nmConfig); !strings.Contains(got, "wifi.backend=wpa_supplicant") {
		t.Fatal(got)
	}
	if r = m.SetupStatus(context.Background()); !r.Ready {
		t.Fatal(r)
	}
	for _, n := range []string{"systemd-resolved.service", "wpa_supplicant.service", "docker.service"} {
		if im, _ := m.fileImage("/etc/systemd/system/" + n); im.Kind != "absent" {
			t.Fatal("unrelated unit masked", n)
		}
	}
}
func TestNetworkSetupFailedBootRestoresOldStackAndDNS(t *testing.T) {
	m, f := setupFixture(t, false)
	setupRun(t, m, true)
	s := setupStateAt(t, m, "awaiting-reboot")
	rebootSetup(t, m, f)
	f.healthy = false
	writeFixture(t, m, "/etc/resolv.conf", "# Generated by NetworkManager\nnameserver 8.8.8.8\n")
	setupReconcile(t, m)
	setupStateAt(t, m, "verifying")
	f.now = f.now.Add(setupGrace + time.Second)
	setupReconcile(t, m)
	setupStateAt(t, m, "rolled-back")
	if f.units["networking.service"].Active != "active" || f.units["networking.service"].Enabled != "enabled" {
		t.Fatal(f.units)
	}
	if im, _ := m.fileImage("/etc/systemd/system/NetworkManager.service"); im.Link != "/dev/null" {
		t.Fatal("installed NM may auto-start after rollback", im)
	}
	if im, _ := m.fileImage(m.profilePath(s, s.Profiles[0])); im.Kind != "absent" {
		t.Fatal(im)
	}
	if got := m.read("/etc/resolv.conf"); got != "nameserver 192.168.1.1" {
		t.Fatal(got)
	}
}
func TestNetworkSetupInterruptedAPTAndCancellation(t *testing.T) {
	for _, reboot := range []bool{false, true} {
		t.Run(fmt.Sprint(reboot), func(t *testing.T) {
			m, f := setupFixture(t, false)
			f.aptFail = true
			if _, e := m.Tasks.Run(context.Background(), "network-manager", m.InstallNetworkManagerWork()); e == nil {
				t.Fatal("APT failure ignored")
			}
			setupStateAt(t, m, "preparing")
			if !m.SetupPending() {
				t.Fatal("operation not guarded")
			}
			if reboot {
				writeFixture(t, m, "/proc/sys/kernel/random/boot_id", "22222222-2222-4222-8222-222222222222")
				_ = os.Remove(m.path(nmRuntimeMask))
				setupReconcile(t, m)
			} else {
				setupRun(t, m, false)
			}
			setupStateAt(t, m, "rolled-back")
			if got := m.read("/etc/network/interfaces"); !strings.Contains(got, "iface eth0 inet dhcp") {
				t.Fatal(got)
			}
		})
	}
}
func TestNetworkSetupCancellationPreservesLocalUnitsAndForeignEdits(t *testing.T) {
	m, f := setupFixture(t, false)
	writeFixture(t, m, "/etc/systemd/system/wmsgd.service", "[Service]\nExecStart=/custom/wmsgd\n")
	setupRun(t, m, true)
	setupRun(t, m, false)
	setupStateAt(t, m, "rolled-back")
	if got := m.read("/etc/systemd/system/wmsgd.service"); !strings.Contains(got, "/custom/wmsgd") {
		t.Fatal(got)
	}
	// A failed restore must not then overwrite a foreign NM unit with a mask.
	setupRun(t, m, true)
	writeFixture(t, m, "/etc/systemd/system/NetworkManager.service", "foreign NM unit")
	if _, err := m.Tasks.Run(context.Background(), "cancel", m.CancelNetworkManagerWork()); err == nil {
		t.Fatal("foreign edit overwritten")
	}
	if got := m.read("/etc/systemd/system/NetworkManager.service"); got != "foreign NM unit" {
		t.Fatal(got)
	}
	_ = f
}
func TestNetworkSetupRefusesComplexSourcesBeforeMutation(t *testing.T) {
	for _, source := range []string{"iface eth0 inet dhcp\n post-up reboot\n", "# generated by cloud-init\niface eth0 inet dhcp\n", "auto eth0\niface eth0 inet manual\n"} {
		m, f := setupFixture(t, false)
		writeFixture(t, m, "/etc/network/interfaces", source)
		if r := m.SetupStatus(context.Background()); r.CanInstall {
			t.Fatal(r)
		}
		if _, e := m.Tasks.Run(context.Background(), "network-manager", m.InstallNetworkManagerWork()); e == nil {
			t.Fatal(source)
		}
		for _, call := range f.calls {
			if strings.HasPrefix(call, "apt-") || strings.Contains(call, "systemctl disable") {
				t.Fatal(call)
			}
		}
		if im, _ := m.fileImage(nmRuntimeMask); im.Kind != "absent" {
			t.Fatal(im)
		}
	}
}
func TestNetworkSetupDetectsInstancesAndRequiresOriginalIPFamilies(t *testing.T) {
	m, f := setupFixture(t, true)
	f.units["dhcpcd@eth0.service"] = unitState{Name: "dhcpcd@eth0.service", Load: "loaded", Active: "active", Enabled: "enabled"}
	if r := m.SetupStatus(context.Background()); !r.RebootRequired || r.Ready {
		t.Fatal(r)
	}
	setupRun(t, m, true)
	s := setupStateAt(t, m, "awaiting-reboot")
	im, _ := m.fileImage("/etc/systemd/system/dhcpcd@eth0.service")
	if im.Link != "/dev/null" {
		t.Fatal(im)
	}
	rebootSetup(t, m, f)
	s.Expected[0].Require6 = true
	if m.setupHealthy(context.Background(), s) {
		t.Fatal("IPv4 alone validated a formerly dual-stack connection")
	}
}
func TestNetworkSetupActiveMaskedNMCanBeEnabled(t *testing.T) {
	m, _ := setupFixture(t, true)
	if err := m.writeImage("/etc/systemd/system/NetworkManager.service", fileImage{Kind: "link", Link: "/dev/null"}); err != nil {
		t.Fatal(err)
	}
	setupRun(t, m, true)
	setupStateAt(t, m, "complete")
	if r := m.SetupStatus(context.Background()); !r.Ready {
		t.Fatal(r)
	}
}

func TestNetworkSetupDoesNotDeleteForeignKeyfileThroughNM(t *testing.T) {
	m, f := setupFixture(t, true)
	f.own = false
	writeFixture(t, m, "/etc/network/interfaces", "auto eth0\niface eth0 inet dhcp\n")
	setupRun(t, m, true)
	s := setupStateAt(t, m, "awaiting-reboot")
	path := m.profilePath(s, s.Profiles[0])
	writeFixture(t, m, path, "foreign administrator edit")
	run := m.Run
	m.Run = func(ctx context.Context, n string, a ...string) (string, error) {
		line := strings.Join(a, " ")
		if strings.Contains(line, "--get-values UUID connection show") {
			return s.Profiles[0].UUID, nil
		}
		if strings.Contains(line, "connection delete") {
			t.Fatal("nmcli would delete the foreign file")
		}
		return run(ctx, n, a...)
	}
	if _, e := m.Tasks.Run(context.Background(), "cancel", m.CancelNetworkManagerWork()); e == nil {
		t.Fatal("foreign edit not reported")
	}
	if got := m.read(path); got != "foreign administrator edit" {
		t.Fatal(got)
	}
}

func TestNetworkSetupExistingNMNeedsRebootForImportedUnmanagedDevice(t *testing.T) {
	m, f := setupFixture(t, true)
	f.own = false
	f.units["networking.service"] = unitState{Name: "networking.service", Load: "loaded", Active: "inactive", Enabled: "disabled"}
	m.Addresses = func(string) ([]string, error) { return nil, nil }
	writeFixture(t, m, "/etc/network/interfaces", "auto eth0\niface eth0 inet dhcp\n")
	r := m.SetupStatus(context.Background())
	if !r.CanInstall || !r.RebootRequired {
		t.Fatal("loaded ifupdown plugin would survive without reboot", r)
	}
}

package network

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jeedom/jeehost/internal/atomicfile"
	"github.com/jeedom/jeehost/internal/tasks"

	"github.com/jeedom/jeehost/internal/nmutil"
)

const oldUUID = "11111111-1111-4111-8111-111111111111"

func staticRequest() Request {
	return Request{Interface: "eth0", Mode: "static", Address: "192.168.1.20/24", Gateway: "192.168.1.1", DNS: []string{"192.168.1.1", "1.1.1.1"}}
}
func writeFixture(t *testing.T, m *Manager, path, contents string) {
	t.Helper()
	if err := atomicfile.Write(m.path(path), []byte(contents), 0600); err != nil {
		t.Fatal(err)
	}
}

type nmFake struct {
	mu              sync.Mutex
	calls           []string
	candidate       bool
	failUp          bool
	failUndo        bool
	assertUndoArmed func()
}

// Named multiline replies include empty properties, just as nmcli does.
func profileReply(fields string, values map[string]string) string {
	var lines []string
	for _, field := range strings.Split(fields, ",") {
		lines = append(lines, field+":"+values[field])
	}
	return strings.Join(lines, "\n")
}

func (f *nmFake) run(_ context.Context, name string, args ...string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	s := strings.Join(args, " ")
	f.calls = append(f.calls, name+" "+s)
	switch {
	case strings.Contains(s, "--mode multiline --fields ipv4.method,"):
		return profileReply(args[8], map[string]string{"ipv4.method": "auto"}), nil
	case strings.Contains(s, "--get-values NAME connection show"):
		if f.candidate {
			for _, call := range f.calls {
				parts := strings.Fields(call)
				if strings.Contains(call, "connection clone") {
					return parts[len(parts)-1], nil
				}
			}
		}
		return "", nil
	case strings.Contains(s, "GENERAL.STATE,GENERAL.CONNECTION,IP4.ADDRESS"):
		candidate := ""
		for _, call := range f.calls {
			parts := strings.Fields(call)
			if strings.Contains(call, "connection clone") {
				candidate = parts[len(parts)-1]
			}
			if strings.Contains(call, "connection load") {
				candidate = strings.TrimSuffix(filepath.Base(parts[len(parts)-1]), ".nmconnection")
			}
		}
		return "GENERAL.STATE:100 (connected)\nGENERAL.CONNECTION:" + candidate + "\nIP4.ADDRESS[1]:192.168.1.20/24", nil
	case strings.Contains(s, "GENERAL.STATE"):
		return "GENERAL.STATE:100 (connected)\nGENERAL.CON-UUID:" + oldUUID + "\nIP4.GATEWAY:192.168.1.1", nil
	case strings.Contains(s, "GENERAL.CON-UUID"):
		return oldUUID, nil
	case strings.Contains(s, "GENERAL.DEVICES"):
		return "eth0", nil
	case strings.Contains(s, "ipv4.method"):
		return "auto", nil
	case strings.Contains(s, "ipv4.routes"), strings.Contains(s, "ipv4.routing-rules"):
		return "", nil
	case strings.Contains(s, "connection clone"):
		if f.assertUndoArmed != nil {
			f.assertUndoArmed()
		}
		f.candidate = true
	case strings.Contains(s, "connection show id jeehost-"):
		if !f.candidate {
			return "", errors.New("not found")
		}
	case strings.Contains(s, "connection up id jeehost-"):
		if f.failUp {
			return "", errors.New("authentication failure with secret that must not be logged")
		}
	case strings.Contains(s, "connection up uuid "+oldUUID):
		if f.failUndo {
			return "", errors.New("offline")
		}
	case strings.Contains(s, "connection delete"):
		f.candidate = false
	case strings.Contains(s, "radio wifi"):
		return "enabled", nil
	}
	return "", nil
}
func fixture(t *testing.T) (*Manager, *nmFake) {
	t.Helper()
	dir := t.TempDir()
	m := New(tasks.New(filepath.Join(dir, "state"), filepath.Join(dir, "run")))
	m.Root = filepath.Join(dir, "host")
	m.ApplyDelay = 0
	m.Timeout = time.Second
	if err := os.MkdirAll(m.path("/sys/class/net/eth0/device"), 0700); err != nil {
		t.Fatal(err)
	}
	f := &nmFake{}
	m.Run = f.run
	return m, f
}

func TestMobileInterfaceCannotUseOrdinaryIPSettings(t *testing.T) {
	m, _ := fixture(t)
	run := m.Run
	m.Run = func(ctx context.Context, name string, args ...string) (string, error) {
		out, err := run(ctx, name, args...)
		if strings.Contains(strings.Join(args, " "), "GENERAL.STATE") {
			out += "\nGENERAL.TYPE:gsm"
		}
		return out, err
	}
	i := m.managed(context.Background(), "eth0")
	if !i.Mobile || !strings.Contains(i.Reason, "Secours 4G") {
		t.Fatal(i)
	}
	_, apply, err := m.prepare(context.Background(), Request{Interface: "eth0", Mode: "dhcp"})
	if err == nil || apply != nil {
		t.Fatal("mobile profile could be cloned by the IP form", err)
	}
}
func waitPending(t *testing.T, m *Manager) *Change {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		p, e := m.PendingStatus()
		if e != nil {
			t.Fatal(e)
		}
		if p != nil && p.Phase == "waiting" {
			return p
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("pending change not reached")
	return nil
}
func TestValidationBeforeHostMutation(t *testing.T) {
	valid := staticRequest()
	valid.Address = "192.168.1.20"
	valid.Mask = "255.255.255.0"
	if err := valid.Validate(); err != nil || valid.Address != "192.168.1.20/24" {
		t.Fatal(valid, err)
	}
	cases := []Request{}
	for _, address := range []string{"192.168.1.0/24", "192.168.1.255/24", "127.0.0.2/24", "224.0.0.2/24", "192.168.1.20/32", "2001:db8::1/64"} {
		r := staticRequest()
		r.Address = address
		cases = append(cases, r)
	}
	r := staticRequest()
	r.Gateway = "192.168.2.1"
	cases = append(cases, r)
	r = staticRequest()
	r.Gateway = "192.168.1.255"
	cases = append(cases, r)
	r = staticRequest()
	r.Interface = "eth0;reboot"
	cases = append(cases, r)
	r = staticRequest()
	r.DNS = []string{"bad"}
	cases = append(cases, r)
	r = staticRequest()
	r.Address = "192.168.1.20"
	r.Mask = "255.0.255.0"
	cases = append(cases, r)
	cases = append(cases, Request{Interface: "eth0", Mode: "dhcp", Gateway: "192.168.1.1"}, Request{Interface: "wlan0", Action: "connect", SSID: "wifi", Password: "tiny"})
	for _, r := range cases {
		m, f := fixture(t)
		_, err := m.Tasks.Run(context.Background(), "network-change", m.Work(r))
		if err == nil {
			t.Errorf("accepted %+v", r)
		}
		if len(f.calls) > 0 {
			t.Fatal("ran host commands for invalid parameters")
		}
	}
}
func TestConfirmedNetworkChangeAndLock(t *testing.T) {
	m, f := fixture(t)
	f.assertUndoArmed = func() {
		var p Pending
		if e := atomicfile.ReadJSON(m.pendingPath(), &p); e != nil || p.OldProfile != oldUUID || p.Phase != "applying" {
			t.Error("undo not durable before clone", p, e)
		}
	}
	if _, err := m.Tasks.Start(context.Background(), "network-change", m.Work(staticRequest())); err != nil {
		t.Fatal(err)
	}
	p := waitPending(t, m)
	if _, err := m.Tasks.Run(context.Background(), "host-update", func(context.Context, *tasks.Progress) error { t.Error("concurrent mutation"); return nil }); err == nil {
		t.Fatal("operation lock not held")
	}
	if err := m.Confirm(p.ID, "192.168.1.10", false); err == nil {
		t.Fatal("old address accepted")
	}
	if err := m.Confirm(p.ID, "192.168.1.20", false); err != nil {
		t.Fatal(err)
	}
	m.Tasks.Wait()
	state, e := m.PendingStatus()
	if e != nil || state != nil {
		t.Fatal(state, e)
	}
	items, _ := m.Tasks.List()
	if items[0].Status != "succeeded" {
		t.Fatal(items)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, s := range f.calls {
		if strings.Contains(s, "connection delete") || strings.Contains(s, "ipv6.") {
			t.Fatal("original profile or IPv6 changed", s)
		}
	}
}
func TestTimeoutAndFailedApplicationRollback(t *testing.T) {
	for _, failure := range []bool{false, true} {
		t.Run(map[bool]string{false: "timeout", true: "apply-failure"}[failure], func(t *testing.T) {
			m, f := fixture(t)
			m.Timeout = 20 * time.Millisecond
			f.failUp = failure
			_, err := m.Tasks.Run(context.Background(), "network-change", m.Work(staticRequest()))
			if err == nil || !strings.Contains(err.Error(), "rétablie") {
				t.Fatal(err)
			}
			if strings.Contains(err.Error(), "secret") {
				t.Fatal("secret in error")
			}
			if f.candidate {
				t.Fatal("temporary profile remains")
			}
			if p, e := m.PendingStatus(); e != nil || p != nil {
				t.Fatal(p, e)
			}
			joined := strings.Join(f.calls, "\n")
			up := strings.Index(joined, "connection up uuid "+oldUUID)
			del := strings.Index(joined, "connection delete id")
			if up < 0 || del < up {
				t.Fatal("old profile must reactivate before removing candidate", joined)
			}
		})
	}
}
func TestRestartRollsBackUnconfirmedAndRetainsConfirmed(t *testing.T) {
	for _, phase := range []string{"applying", "waiting", "rollback", "confirmed"} {
		t.Run(phase, func(t *testing.T) {
			m, f := fixture(t)
			id, _ := nmutil.NewUUID()
			p := &Pending{ID: id, Interface: "eth0", Manager: "NetworkManager", Deadline: time.Now().Add(time.Hour), Phase: phase, OldProfile: oldUUID, Candidate: "jeehost-" + id}
			f.candidate = true
			f.calls = append(f.calls, "connection clone uuid "+oldUUID+" "+p.Candidate)
			if e := m.save(p); e != nil {
				t.Fatal(e)
			}
			m2 := New(tasks.New(filepath.Dir(m.Tasks.Dir), filepath.Dir(m.Tasks.LockPath)))
			m2.Root = m.Root
			m2.Run = f.run
			if e := m2.Recover(context.Background()); e != nil {
				t.Fatal(e)
			}
			m2.Tasks.Wait()
			if p, e := m2.PendingStatus(); e != nil || p != nil {
				t.Fatal(p, e)
			}
			if phase == "confirmed" && !f.candidate {
				t.Fatal("confirmed profile removed after restart")
			}
			if phase != "confirmed" && f.candidate {
				t.Fatal("unconfirmed candidate retained")
			}
		})
	}
}
func TestRollbackFailureBlocksOtherMutationsAndRetries(t *testing.T) {
	m, f := fixture(t)
	m.Timeout = time.Millisecond
	f.failUndo = true
	if _, e := m.Tasks.Run(context.Background(), "network-change", m.Work(staticRequest())); e == nil {
		t.Fatal("rollback failure ignored")
	}
	p, e := m.PendingStatus()
	if e != nil || p == nil || p.Phase != "rollback" {
		t.Fatal(p, e)
	}
	if _, e = m.Tasks.Run(context.Background(), "jeedom-reset", func(context.Context, *tasks.Progress) error { t.Fatal("reset during pending undo"); return nil }); e == nil {
		t.Fatal("pending undo not blocking")
	}
	f.failUndo = false
	if e = m.Recover(context.Background()); e != nil {
		t.Fatal(e)
	}
	m.Tasks.Wait()
	if p, e = m.PendingStatus(); e != nil || p != nil {
		t.Fatal(p, e)
	}
}
func TestFileRollbackDoesNotOverwriteExternalChanges(t *testing.T) {
	m, _ := fixture(t)
	id, _ := nmutil.NewUUID()
	p := &Pending{ID: id, Interface: "eth0", Manager: "systemd-networkd", Phase: "waiting", Deadline: time.Now().Add(time.Minute), File: "/etc/systemd/network/10-eth0.network", Before: []byte("before"), AfterHash: digest([]byte("after")), FileMode: 0600}
	for _, current := range []string{"after", "third-party"} {
		writeFixture(t, m, p.File, current)
		if e := m.save(p); e != nil {
			t.Fatal(e)
		}
		e := m.undo(context.Background(), p)
		if current == "third-party" {
			if e == nil || m.read(p.File) != current {
				t.Fatal("external changes lost", e)
			}
		} else if e != nil || m.read(p.File) != "before" {
			t.Fatal(e, m.read(p.File))
		}
	}
}
func TestWiFiSecrets(t *testing.T) {
	id, _ := nmutil.NewUUID()
	p := &Pending{ID: id, Interface: "wlan0", Manager: "NetworkManager", Deadline: time.Now().Add(time.Minute), Phase: "applying", Candidate: "jeehost-" + id}
	r := Request{Interface: "wlan0", Action: "connect", SSID: "a:b\\ c", Security: "wpa-psk", Password: "my secret\\word"}
	if e := r.Validate(); e != nil {
		t.Fatal(e)
	}
	key := wifiKeyfile(r, p)
	if !strings.Contains(key, "psk=my\\ssecret\\\\word") || !strings.Contains(key, "ssid=97;58;98;92;32;99;") {
		t.Fatal("keyfile escaping invalid", key)
	}
	b, _ := json.Marshal(p.Public())
	if strings.Contains(string(b), "psk") || strings.Contains(string(b), r.Password) || strings.Contains(string(b), "before") {
		t.Fatal("private undo exposed")
	}
	fields := splitTerse(`*:a\:b\\c:80:WPA2`)
	if len(fields) != 4 || fields[1] != `a:b\c` {
		t.Fatal(fields)
	}
}
func TestPhysicalAndLegacyObservation(t *testing.T) {
	m, _ := fixture(t)
	if m.supportedInterface("docker0") || m.supportedInterface("../eth0") {
		t.Fatal("virtual/invalid interface accepted")
	}
	writeFixture(t, m, "/etc/network/interfaces", "auto eth0\niface eth0 inet dhcp\n")
	i := m.managed(context.Background(), "eth0")
	if i.Manager != "NetworkManager" {
		t.Fatal("only NetworkManager should manage new changes", i)
	}

}

func TestIfupdownRuntimeAndRollbackIncludeUnchangedIPv6(t *testing.T) {
	m, _ := fixture(t)
	before := "auto eth0\niface eth0 inet dhcp\n\niface eth0 inet6 static\n    address 2001:db8::2/64\n"
	writeFixture(t, m, "/etc/network/interfaces", before)
	after := strings.Replace(before, "iface eth0 inet dhcp", "iface eth0 inet static\n    address 192.168.1.20/24\n    gateway 192.168.1.1", 1)
	var e error
	p := &Pending{Interface: "eth0", Manager: "ifupdown", File: "/etc/network/interfaces", Before: []byte(before), After: []byte(after), AfterHash: digest([]byte(after)), FileMode: 0600}
	var configs []string
	m.Run = func(_ context.Context, name string, args ...string) (string, error) {
		if name == "ifdown" || name == "ifup" {
			b, e := os.ReadFile(args[2])
			if e != nil {
				t.Fatal(e)
			}
			configs = append(configs, string(b))
			if args[len(args)-1] != "eth0" {
				t.Fatal("other interface targeted")
			}
		}
		return "", nil
	}
	writeFixture(t, m, p.File, after)
	if e = m.reload(context.Background(), p); e != nil {
		t.Fatal(e)
	}
	if len(configs) != 2 || !strings.Contains(configs[0], "inet dhcp") || !strings.Contains(configs[1], "inet static") {
		t.Fatal(configs)
	}
	if e = m.undo(context.Background(), p); e != nil {
		t.Fatal(e)
	}
	if len(configs) != 4 || !strings.Contains(configs[2], "inet static") || !strings.Contains(configs[3], "inet dhcp") {
		t.Fatal(configs)
	}
	for _, c := range configs {
		if !strings.Contains(c, "address 2001:db8::2/64") {
			t.Fatal("IPv6 not restored", c)
		}
	}
}

func TestWiFiWithoutHardwareModelAndSharedRadio(t *testing.T) {
	m, f := fixture(t)
	for _, name := range []string{"wlan0", "wlan1"} {
		for _, dir := range []string{"device", "wireless"} {
			if err := os.MkdirAll(m.path("/sys/class/net/"+name+"/"+dir), 0700); err != nil {
				t.Fatal(err)
			}
		}
	}
	radio := m.path("/sys/devices/wifi/ieee80211/phy0")
	if err := os.MkdirAll(radio, 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"wlan0", "wlan1"} {
		if err := os.Symlink(radio, m.path("/sys/class/net/"+name+"/phy80211")); err != nil {
			t.Fatal(err)
		}
	}
	m.Run = func(ctx context.Context, name string, args ...string) (string, error) {
		s := strings.Join(args, " ")
		if strings.Contains(s, "GENERAL.CON-UUID") && strings.Contains(s, "wlan") {
			return "GENERAL.STATE:100 (connected)\nGENERAL.CON-UUID:--", nil
		}
		if strings.Contains(s, "IN-USE,SSID,SIGNAL,SECURITY") {
			return "*:Maison:82:WPA2", nil
		}
		return f.run(ctx, name, args...)
	}
	// Neither a hostname, a Jeedom package nor a factory/model marker is needed.
	for _, name := range []string{"wlan0", "wlan1"} {
		if err := m.CheckTarget(Request{Interface: name, Action: "connect"}); err != nil {
			t.Fatal(err)
		}
		aps, err := m.Scan(context.Background(), name)
		if err != nil || len(aps) != 1 || aps[0].SSID != "Maison" {
			t.Fatal(name, aps, err)
		}
	}
	// wlan1 remains configurable with phy80211 alone (no legacy WEXT sysfs).
	if err := os.Remove(m.path("/sys/class/net/wlan1/wireless")); err != nil {
		t.Fatal(err)
	}
	if err := m.CheckTarget(Request{Interface: "wlan1", Action: "connect"}); err != nil {
		t.Fatal(err)
	}
	report := m.Inspect(context.Background())
	radios := map[string]string{}
	for _, i := range report.Interfaces {
		if i.Wireless {
			if i.Reason != "" {
				t.Fatal(i)
			}
			radios[i.Name] = i.Radio
		}
	}
	if len(radios) != 2 || radios["wlan0"] != "phy0" || radios["wlan1"] != "phy0" {
		t.Fatal(radios)
	}
	if err := m.CheckTarget(Request{Interface: "eth0", Action: "connect"}); err == nil {
		t.Fatal("Ethernet accepted as Wi-Fi")
	}
	request := Request{Interface: "wlan0", Action: "connect", SSID: "Maison", Security: "wpa-psk", Password: "correct-password"}
	if _, err := m.Tasks.Start(context.Background(), "network-change", m.Work(request)); err != nil {
		t.Fatal(err)
	}
	pending := waitPending(t, m)
	if err := m.Confirm(pending.ID, "", true); err != nil {
		t.Fatal(err)
	}
	m.Tasks.Wait()
	profile := "/etc/NetworkManager/system-connections/jeehost-" + pending.ID + ".nmconnection"
	info, err := os.Stat(m.path(profile))
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatal(info, err)
	}
	if !strings.Contains(m.read(profile), "psk=correct-password") {
		t.Fatal("Wi-Fi profile was not persisted")
	}
	for _, call := range f.calls {
		if strings.Contains(call, "correct-password") {
			t.Fatal("password passed as process argument")
		}
	}
}

func TestWiFiDisconnectOnGenericHost(t *testing.T) {
	m, f := fixture(t)
	m.Timeout = 20 * time.Millisecond
	for _, dir := range []string{"device", "wireless"} {
		if err := os.MkdirAll(m.path("/sys/class/net/wlan0/"+dir), 0700); err != nil {
			t.Fatal(err)
		}
	}
	m.Run = func(ctx context.Context, name string, args ...string) (string, error) {
		if strings.Contains(strings.Join(args, " "), "GENERAL.DEVICES") {
			return "wlan0", nil
		}
		return f.run(ctx, name, args...)
	}
	_, err := m.Tasks.Run(context.Background(), "network-change", m.Work(Request{Interface: "wlan0", Action: "disconnect"}))
	if err == nil || !strings.Contains(err.Error(), "rétablie") {
		t.Fatal(err)
	}
	calls := strings.Join(f.calls, "\n")
	if !strings.Contains(calls, "device disconnect wlan0") || !strings.Contains(calls, "connection up uuid "+oldUUID+" ifname wlan0") {
		t.Fatal(calls)
	}
}

func TestConfirmationWindowStartsAfterSlowActivation(t *testing.T) {
	m, f := fixture(t)
	m.Timeout = 3 * time.Second
	activationFinished := make(chan time.Time, 1)
	m.Run = func(ctx context.Context, n string, args ...string) (string, error) {
		if strings.Contains(strings.Join(args, " "), "connection up id jeehost-") {
			time.Sleep(250 * time.Millisecond)
			out, err := f.run(ctx, n, args...)
			activationFinished <- time.Now()
			return out, err
		}
		return f.run(ctx, n, args...)
	}
	if _, err := m.Tasks.Start(context.Background(), "network-change", m.Work(staticRequest())); err != nil {
		t.Fatal(err)
	}
	pending := waitPending(t, m)
	select {
	case finishedAt := <-activationFinished:
		if pending.Deadline.Before(finishedAt.Add(m.Timeout)) {
			t.Fatalf("confirmation deadline %s does not allow %s after activation finished at %s", pending.Deadline, m.Timeout, finishedAt)
		}
	default:
		t.Fatal("confirmation opened before the activation command finished")
	}
	if err := m.Confirm(pending.ID, "192.168.1.20", false); err != nil {
		t.Fatal(err)
	}
	m.Tasks.Wait()
	items, _ := m.Tasks.List()
	if items[0].Status != "succeeded" {
		t.Fatal(items)
	}
}

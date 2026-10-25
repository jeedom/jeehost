package host

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func timeFixture(t *testing.T, unit string) (*Controller, *[]string) {
	t.Helper()
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "run/systemd/system"), 0755)
	os.MkdirAll(filepath.Join(root, "etc/chrony"), 0755)
	os.WriteFile(filepath.Join(root, chronyConfig), []byte("pool 0.fr.pool.ntp.org iburst\n"), 0644)
	calls := []string{}
	c := &Controller{Root: root, Run: func(ctx context.Context, name string, args ...string) ([]byte, error) {
		calls = append(calls, name+" "+strings.Join(args, " "))
		switch {
		case name == "systemctl" && args[0] == "show":
			if unit == "" {
				return []byte("Id=chrony.service\nLoadState=not-found\nActiveState=inactive\nUnitFileState=\n"), nil
			}
			return []byte("Id=" + unit + "\nLoadState=loaded\nActiveState=active\nUnitFileState=enabled\n"), nil
		case name == "timedatectl" && args[0] == "list-timezones":
			return []byte("Europe/Paris\nEtc/UTC\n"), nil
		case name == "timedatectl" && args[0] == "show":
			return []byte("Timezone=Europe/Paris\n"), nil
		case name == "chronyc" && args[0] == "-c":
			return []byte("CB00710F,203.0.113.15,2,1234,0,0,0,0,0,0,0,0,1,Normal"), nil
		}
		return nil, nil
	}}
	return c, &calls
}
func TestTimeRequestValidation(t *testing.T) {
	for _, server := range []string{"0.fr.pool.ntp.org", "ntp.lan", "192.168.1.1", "2001:db8::1", "pool.ntp.org."} {
		if err := (TimeRequest{Timezone: "Europe/Paris", Servers: []string{server}}).Validate(); err != nil {
			t.Fatal(server, err)
		}
	}
	for _, server := range []string{"", "https://ntp.org", "ntp.org/path", "x\nNTP=bad", "-x", "x..net", "x:123", "$(reboot)", "x #bad", strings.Repeat("a", 64) + ".net"} {
		if (TimeRequest{Timezone: "UTC", Servers: []string{server}}).Validate() == nil {
			t.Fatal("accepted", server)
		}
	}
	for _, zone := range []string{"", "../etc/passwd", "/UTC", "UTC\nfoo"} {
		if (TimeRequest{Timezone: zone}).Validate() == nil {
			t.Fatal("zone accepted", zone)
		}
	}
}
func TestChronyStatusAndConfiguration(t *testing.T) {
	c, calls := timeFixture(t, chronyUnit)
	r := c.TimeStatus(context.Background())
	if r.Error != "" || !r.ChronyInstalled || r.NeedsSetup || !r.Enabled || !r.Synchronized || r.Server != "203.0.113.15" || r.Timezone != "Europe/Paris" || len(r.Servers) != 1 || time.Since(r.CurrentTime) > time.Second {
		t.Fatal(r)
	}
	if err := c.ConfigureTime(context.Background(), TimeRequest{Timezone: "Europe/Paris", Servers: []string{"192.168.1.1", "2001:db8::1"}}); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(c.Root, chronyConfig))
	if err != nil || !strings.Contains(string(b), "server 192.168.1.1 iburst\nserver 2001:db8::1 iburst\n") {
		t.Fatal(string(b), err)
	}
	if !strings.Contains(strings.Join(*calls, "\n"), "timedatectl set-timezone Europe/Paris") {
		t.Fatal(*calls)
	}
	before := len(*calls)
	for _, r := range []TimeRequest{{Timezone: "Bogus/Timezone", Servers: []string{"pool.ntp.org"}}, {Timezone: "UTC"}} {
		if c.ConfigureTime(context.Background(), r) == nil {
			t.Fatal("invalid configuration accepted", r)
		}
	}
	for _, call := range (*calls)[before:] {
		if strings.Contains(call, "restart") || strings.Contains(call, "set-timezone") {
			t.Fatal("mutated invalid request", call)
		}
	}
}

func TestChronyStatusRequiresSetupWithoutMutatingTheHost(t *testing.T) {
	for _, tc := range []struct {
		name, output              string
		installed, needs, enabled bool
	}{
		{"absent", "Id=systemd-timesyncd.service\nLoadState=loaded\nActiveState=active\nUnitFileState=enabled", false, true, false},
		{"ready", "Id=chrony.service\nLoadState=loaded\nActiveState=active\nUnitFileState=enabled", true, false, true},
		{"inactive", "Id=chrony.service\nLoadState=loaded\nActiveState=inactive\nUnitFileState=disabled", true, true, false},
		{"not-enabled", "Id=chrony.service\nLoadState=loaded\nActiveState=active\nUnitFileState=disabled", true, true, true},
		{"runtime-only", "Id=chrony.service\nLoadState=loaded\nActiveState=active\nUnitFileState=enabled-runtime", true, true, true},
		{"runtime-competitor", "Id=chrony.service\nLoadState=loaded\nActiveState=active\nUnitFileState=enabled\n\nId=ntpsec.service\nLoadState=loaded\nActiveState=inactive\nUnitFileState=enabled-runtime", true, true, false},
		{"activating", "Id=chrony.service\nLoadState=loaded\nActiveState=activating\nUnitFileState=enabled", true, true, false},
		{"masked", "Id=chrony.service\nLoadState=masked\nActiveState=inactive\nUnitFileState=masked", true, true, false},
		{"conflict", "Id=chrony.service\nLoadState=loaded\nActiveState=active\nUnitFileState=enabled\n\nId=ntpsec.service\nLoadState=loaded\nActiveState=activating\nUnitFileState=disabled", true, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, calls := timeFixture(t, chronyUnit)
			run := c.Run
			c.Run = func(ctx context.Context, n string, a ...string) ([]byte, error) {
				out, err := run(ctx, n, a...)
				if n == "systemctl" && a[0] == "show" {
					return []byte(tc.output), nil
				}
				return out, err
			}
			r := c.TimeStatus(context.Background())
			if r.Error != "" || r.ChronyInstalled != tc.installed || r.NeedsSetup != tc.needs || r.Enabled != tc.enabled || tc.needs && r.Synchronized {
				t.Fatal(r)
			}
			for _, call := range *calls {
				if strings.Contains(call, " enable ") || strings.Contains(call, "disable") || strings.Contains(call, "restart") || strings.Contains(call, "apt-get") || strings.Contains(call, "makestep") {
					t.Fatal("read mutated host", call)
				}
			}
			if tc.needs {
				before := len(*calls)
				if c.ConfigureTime(context.Background(), TimeRequest{Timezone: "UTC", Servers: []string{"pool.ntp.org"}}) == nil || c.SyncTime(context.Background()) == nil {
					t.Fatal("unconfigured Chrony accepted")
				}
				for _, call := range (*calls)[before:] {
					if strings.Contains(call, "restart") || strings.Contains(call, "makestep") {
						t.Fatal(call)
					}
				}
			}
		})
	}
}

func TestChronyStatusDoesNotTrustAnotherDaemonsSynchronization(t *testing.T) {
	c, _ := timeFixture(t, chronyUnit)
	run := c.Run
	c.Run = func(ctx context.Context, n string, a ...string) ([]byte, error) {
		if n == "timedatectl" && a[0] == "show" {
			return []byte("Timezone=Europe/Paris\nNTPSynchronized=yes\n"), nil
		}
		if n == "chronyc" && a[0] == "waitsync" {
			return nil, errors.New("not synchronized")
		}
		return run(ctx, n, a...)
	}
	r := c.TimeStatus(context.Background())
	if r.Error != "" || r.Synchronized || r.Server != "" {
		t.Fatal(r)
	}
}

func TestChronyConfigurationPreservesSettingsAndRollsBack(t *testing.T) {
	c, _ := timeFixture(t, chronyUnit)
	path := filepath.Join(c.Root, chronyConfig)
	old := "# keep me\ndriftfile /var/lib/clock\nserver old.example iburst\npool other.example\n"
	os.WriteFile(path, []byte(old), 0600)
	os.Chmod(path, 0600)
	if err := c.ConfigureTime(context.Background(), TimeRequest{Timezone: "UTC", Servers: []string{"new.example"}}); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(path)
	info, _ := os.Stat(path)
	if strings.Contains(string(b), "old.example") || strings.Contains(string(b), "other.example") || !strings.Contains(string(b), "driftfile /var/lib/clock") || !strings.Contains(string(b), "server new.example iburst") || info.Mode().Perm() != 0600 {
		t.Fatal(string(b), info.Mode())
	}
	os.WriteFile(path, []byte(old), 0600)
	run := c.Run
	c.Run = func(ctx context.Context, n string, a ...string) ([]byte, error) {
		if n == "systemctl" && a[0] == "restart" {
			return nil, errors.New("restart failed")
		}
		return run(ctx, n, a...)
	}
	if c.ConfigureTime(context.Background(), TimeRequest{Timezone: "UTC", Servers: []string{"new.example"}}) == nil {
		t.Fatal("restart failure hidden")
	}
	b, _ = os.ReadFile(path)
	if string(b) != old {
		t.Fatal("original not restored", string(b))
	}
}

func TestChronySetupDisablesOnlyKnownCompetingUnits(t *testing.T) {
	c, calls := timeFixture(t, chronyUnit)
	active, enabled := map[string]bool{"ntpsec.service": true}, map[string]bool{"ntpsec.service": true, "systemd-timesyncd.service": true}
	run := c.Run
	c.Run = func(ctx context.Context, n string, a ...string) ([]byte, error) {
		out, err := run(ctx, n, a...)
		if n == "systemctl" && a[0] == "show" {
			var blocks []string
			for _, unit := range []string{chronyUnit, "ntpsec.service", "ntpsec.service", "systemd-timesyncd.service"} {
				state, autostart := "inactive", "disabled"
				if active[unit] {
					state = "active"
				}
				if enabled[unit] {
					autostart = "enabled"
				}
				blocks = append(blocks, "Id="+unit+"\nLoadState=loaded\nActiveState="+state+"\nUnitFileState="+autostart)
			}
			return []byte(strings.Join(blocks, "\n\n")), nil
		}
		if n == "systemctl" && a[0] == "disable" {
			active[a[len(a)-1]] = false
			enabled[a[len(a)-1]] = false
		}
		if n == "systemctl" && a[0] == "enable" {
			active[chronyUnit] = true
			enabled[chronyUnit] = true
		}
		return out, err
	}
	path := filepath.Join(c.Root, chronyConfig)
	before, _ := os.ReadFile(path)
	if err := c.SetupChrony(context.Background()); err != nil {
		t.Fatal(err)
	}
	after, _ := os.ReadFile(path)
	if string(before) != string(after) || active["ntpsec.service"] || enabled["systemd-timesyncd.service"] || !active[chronyUnit] || !enabled[chronyUnit] {
		t.Fatal(active, enabled, string(after))
	}
	all := strings.Join(*calls, "\n")
	if strings.Count(all, "disable --now -- ntpsec.service") != 1 || strings.Contains(all, "timedatectl set-") || strings.Contains(all, "stop chrony") {
		t.Fatal(all)
	}
	callsBefore := len(*calls)
	if err := c.SetupChrony(context.Background()); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.Join((*calls)[callsBefore:], "\n"), "disable") {
		t.Fatal("stable setup disables services again", *calls)
	}
}

func TestChronySetupUnmasksAndEnablesAtBoot(t *testing.T) {
	c, calls := timeFixture(t, chronyUnit)
	masked, active, enabled := true, false, false
	run := c.Run
	c.Run = func(ctx context.Context, n string, a ...string) ([]byte, error) {
		out, err := run(ctx, n, a...)
		if n == "systemctl" {
			switch a[0] {
			case "show":
				load, state, boot := "loaded", "inactive", "disabled"
				if masked {
					load, boot = "masked", "masked"
				}
				if active {
					state = "active"
				}
				if enabled {
					boot = "enabled"
				}
				return []byte("Id=chrony.service\nLoadState=" + load + "\nActiveState=" + state + "\nUnitFileState=" + boot), nil
			case "unmask":
				if len(a) > 2 && a[1] == "--runtime" {
					masked = false
				}
			case "enable":
				if masked {
					return nil, errors.New("runtime mask still present")
				}
				active, enabled = true, true
			}
		}
		return out, err
	}
	if err := c.SetupChrony(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !active || !enabled || !strings.Contains(strings.Join(*calls, "\n"), "systemctl enable --now chrony.service") {
		t.Fatal(active, enabled, *calls)
	}
}

func TestChronySetupRefusesUnknownInventoryAndInvalidConfiguration(t *testing.T) {
	for _, bad := range []string{"inventory", "configuration", "start"} {
		t.Run(bad, func(t *testing.T) {
			c, calls := timeFixture(t, chronyUnit)
			run := c.Run
			c.Run = func(ctx context.Context, n string, a ...string) ([]byte, error) {
				if bad == "inventory" && n == "systemctl" && a[0] == "show" {
					return []byte("Id=unexpected.service\nLoadState=loaded\nActiveState=active"), nil
				}
				if bad == "configuration" && n == "chronyd" {
					return nil, errors.New("bad config")
				}
				if bad == "start" && n == "systemctl" && a[0] == "enable" {
					return nil, errors.New("start failed")
				}
				return run(ctx, n, a...)
			}
			if c.SetupChrony(context.Background()) == nil {
				t.Fatal("setup failure hidden")
			}
			if bad != "start" && strings.Contains(strings.Join(*calls, "\n"), "systemctl enable") {
				t.Fatal(*calls)
			}
		})
	}
}

func TestChronySyncRejectsStaleZeroAndMalformedReferences(t *testing.T) {
	for _, tracking := range []string{"CB00710F,203.0.113.15,2,1234,0,0", "00000000,0.0.0.0,0,0.000000,0,0", "bad", "a,b,c,NaN", "a,b,c,+Inf"} {
		c, calls := timeFixture(t, chronyUnit)
		run := c.Run
		c.Run = func(ctx context.Context, n string, a ...string) ([]byte, error) {
			if n == "chronyc" && a[0] == "-c" {
				return []byte(tracking), nil
			}
			return run(ctx, n, a...)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Millisecond)
		err := c.SyncTime(ctx)
		cancel()
		if err == nil || strings.Contains(strings.Join(*calls, "\n"), "waitsync 30") {
			t.Fatal("invalid reference accepted", tracking, err, *calls)
		}
	}
}
func TestTimeStatusMissingTimezone(t *testing.T) {
	for _, tc := range []struct {
		name, link, file, local, utc, want string
	}{
		{name: "absolute link", link: "/usr/share/zoneinfo/Europe/Paris", want: "Europe/Paris"},
		{name: "relative link", link: "../usr/share/zoneinfo/Etc/UTC", want: "Etc/UTC"},
		{name: "timezone file", file: "Europe/Paris\n", want: "Europe/Paris"},
		{name: "copied UTC", local: "TZif UTC", utc: "TZif UTC", want: "Etc/UTC"},
		{name: "unidentified copy", local: "TZif other", utc: "TZif UTC"},
		{name: "invalid file", file: "../etc/passwd\n"},
		{name: "no timezone information"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := timeFixture(t, "chrony.service")
			run := c.Run
			c.Run = func(ctx context.Context, name string, args ...string) ([]byte, error) {
				if name == "timedatectl" && args[0] == "show" {
					return []byte("Timezone=\nNTP=yes\nNTPSynchronized=no\n"), nil
				}
				return run(ctx, name, args...)
			}
			if err := os.MkdirAll(filepath.Join(c.Root, "etc"), 0755); err != nil {
				t.Fatal(err)
			}
			if tc.link != "" {
				if err := os.Symlink(tc.link, filepath.Join(c.Root, "etc/localtime")); err != nil {
					t.Fatal(err)
				}
			}
			for path, value := range map[string]string{"etc/timezone": tc.file, "etc/localtime": tc.local, "usr/share/zoneinfo/Etc/UTC": tc.utc} {
				if value == "" {
					continue
				}
				path = filepath.Join(c.Root, path)
				if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(value), 0644); err != nil {
					t.Fatal(err)
				}
			}
			if r := c.TimeStatus(context.Background()); r.Error != "" || r.Timezone != tc.want {
				t.Fatal(r)
			}
		})
	}
}
func TestPowerUsesDelayedSystemdAndRejectsArbitraryAction(t *testing.T) {
	c, calls := timeFixture(t, "systemd-timesyncd.service")
	if err := c.Power(context.Background(), "reboot"); err != nil {
		t.Fatal(err)
	}
	if len(*calls) != 1 || !strings.Contains((*calls)[0], "--on-active=5s") || !strings.HasSuffix((*calls)[0], "systemctl --no-block reboot") {
		t.Fatal(*calls)
	}
	if c.Power(context.Background(), "reboot; rm") == nil || len(*calls) != 1 {
		t.Fatal("arbitrary command accepted")
	}
}

func TestChronySyncWaitsForNewReference(t *testing.T) {
	c, _ := timeFixture(t, "chrony.service")
	run := c.Run
	reads := 0
	waited := false
	c.Run = func(ctx context.Context, n string, a ...string) ([]byte, error) {
		if n == "chronyc" && a[0] == "-c" {
			reads++
			if reads == 1 {
				return []byte("CB00710F,203.0.113.15,2,1234,0,0"), nil
			}
			return []byte("CB00710F,203.0.113.15,2,1235,0,0"), nil
		}
		if n == "chronyc" && a[0] == "waitsync" {
			waited = true
		}
		return run(ctx, n, a...)
	}
	if err := c.SyncTime(context.Background()); err != nil || !waited || reads < 2 {
		t.Fatal(err, waited, reads)
	}
}

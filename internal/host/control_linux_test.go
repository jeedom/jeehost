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
	calls := []string{}
	c := &Controller{Root: root, Run: func(ctx context.Context, name string, args ...string) ([]byte, error) {
		line := name + " " + strings.Join(args, " ")
		calls = append(calls, line)
		switch {
		case name == "systemctl" && args[0] == "show":
			return []byte("Id=" + unit + "\nLoadState=loaded\nActiveState=active\n"), nil
		case name == "timedatectl" && args[0] == "list-timezones":
			return []byte("Europe/Paris\nEtc/UTC\n"), nil
		case name == "timedatectl" && args[0] == "show":
			// Unlike systemctl, timedatectl treats each --property value as one
			// name. A comma-separated filter succeeds but prints no properties.
			values := map[string]string{"Timezone": "Europe/Paris", "NTP": "yes", "NTPSynchronized": "yes"}
			var out []string
			for _, arg := range args[1:] {
				if name, ok := strings.CutPrefix(arg, "--property="); ok {
					if value, exists := values[name]; exists {
						out = append(out, name+"="+value)
					}
				}
			}
			return []byte(strings.Join(out, "\n")), nil
		case name == "timedatectl" && args[0] == "show-timesync":
			return []byte("SystemNTPServers=0.fr.pool.ntp.org 192.168.1.1\nServerName=0.fr.pool.ntp.org\n"), nil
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
func TestTimeStatusAndTimesyncConfiguration(t *testing.T) {
	c, calls := timeFixture(t, "systemd-timesyncd.service")
	r := c.TimeStatus(context.Background())
	if r.Error != "" || r.Timezone != "Europe/Paris" || !r.Enabled || !r.Synchronized || r.Server != "0.fr.pool.ntp.org" || len(r.Servers) != 2 || time.Since(r.CurrentTime) > time.Second {
		t.Fatal(r)
	}
	if err := c.ConfigureTime(context.Background(), TimeRequest{Timezone: "Europe/Paris", Servers: []string{"192.168.1.1", "2001:db8::1"}}); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(c.Root, timeServices[0].path))
	if err != nil || !strings.Contains(string(b), "NTP=\nNTP=192.168.1.1 2001:db8::1\n") {
		t.Fatal(string(b), err)
	}
	if !strings.Contains(strings.Join(*calls, "\n"), "timedatectl set-timezone Europe/Paris") {
		t.Fatal(*calls)
	}
	before := len(*calls)
	if c.ConfigureTime(context.Background(), TimeRequest{Timezone: "Bogus/Timezone"}) == nil {
		t.Fatal("unknown timezone accepted")
	}
	for _, call := range (*calls)[before:] {
		if strings.Contains(call, "restart") || strings.Contains(call, "set-timezone") {
			t.Fatal("mutated invalid timezone", call)
		}
	}
}

func TestTimeStatusSynchronizationForEachDaemon(t *testing.T) {
	for _, service := range timeServices {
		for _, synchronized := range []string{"yes", "no"} {
			t.Run(service.unit+"/"+synchronized, func(t *testing.T) {
				c, _ := timeFixture(t, service.unit)
				run := c.Run
				c.Run = func(ctx context.Context, name string, args ...string) ([]byte, error) {
					out, err := run(ctx, name, args...)
					if name == "timedatectl" && args[0] == "show" {
						out = []byte(strings.ReplaceAll(string(out), "NTPSynchronized=yes", "NTPSynchronized="+synchronized))
					}
					return out, err
				}
				r := c.TimeStatus(context.Background())
				if r.Error != "" || r.Service != service.unit || !r.Enabled || r.Timezone != "Europe/Paris" || r.Synchronized != (synchronized == "yes") {
					t.Fatal(r)
				}
			})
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
			c, _ := timeFixture(t, "ntp.service")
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
func TestTimeConfigurationPreservesSettingsAndRollsBack(t *testing.T) {
	for _, service := range timeServices[1:] {
		t.Run(service.unit, func(t *testing.T) {
			c, _ := timeFixture(t, service.unit)
			path := filepath.Join(c.Root, service.path)
			os.MkdirAll(filepath.Dir(path), 0755)
			old := "# keep me\ndriftfile /var/lib/clock\nserver old.example iburst\npool other.example\n"
			os.WriteFile(path, []byte(old), 0600)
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
		})
	}
}
func TestTimeServiceAliasAndConflict(t *testing.T) {
	c, _ := timeFixture(t, "ntpsec.service")
	c.Run = func(context.Context, string, ...string) ([]byte, error) {
		return []byte("Id=ntpsec.service\nLoadState=loaded\nActiveState=active\n\nId=ntpsec.service\nLoadState=loaded\nActiveState=active"), nil
	}
	if _, err := c.timeService(context.Background()); err != nil {
		t.Fatal(err)
	}
	c.Run = func(context.Context, string, ...string) ([]byte, error) {
		return []byte("Id=chrony.service\nLoadState=loaded\nActiveState=active\n\nId=systemd-timesyncd.service\nLoadState=loaded\nActiveState=active"), nil
	}
	if _, err := c.timeService(context.Background()); err == nil {
		t.Fatal("multiple daemons accepted")
	}
}
func TestSyncRequiresNewMeasurementAndRestartsNTPAfterFailure(t *testing.T) {
	c, _ := timeFixture(t, "systemd-timesyncd.service")
	marker := filepath.Join(c.Root, "run/systemd/timesync/synchronized")
	os.MkdirAll(filepath.Dir(marker), 0755)
	os.WriteFile(marker, nil, 0644)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	if c.SyncTime(ctx) == nil {
		t.Fatal("stale marker accepted")
	}
	run := c.Run
	c.Run = func(ctx context.Context, n string, a ...string) ([]byte, error) {
		if n == "systemctl" && a[0] == "restart" {
			os.Chtimes(marker, time.Now(), time.Now().Add(time.Second))
		}
		return run(ctx, n, a...)
	}
	if err := c.SyncTime(context.Background()); err != nil {
		t.Fatal(err)
	}
	c, calls := timeFixture(t, "ntpsec.service")
	run = c.Run
	c.Run = func(ctx context.Context, n string, a ...string) ([]byte, error) {
		if n == "ntpd" {
			*calls = append(*calls, "ntpd")
			return nil, context.DeadlineExceeded
		}
		return run(ctx, n, a...)
	}
	if c.SyncTime(context.Background()) == nil {
		t.Fatal("ntpd failure hidden")
	}
	if !strings.Contains(strings.Join(*calls, "\n"), "systemctl start ntpsec.service") {
		t.Fatal("daemon not restarted", *calls)
	}
	c, _ = timeFixture(t, "chrony.service")
	run = c.Run
	c.Run = func(ctx context.Context, n string, a ...string) ([]byte, error) {
		if n == "chronyc" && a[0] == "-c" {
			return []byte("CB00710F,203.0.113.15,2,1234,0,0"), nil
		}
		return run(ctx, n, a...)
	}
	ctx2, cancel2 := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel2()
	if c.SyncTime(ctx2) == nil {
		t.Fatal("stale chrony measurement accepted")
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
func TestTimesyncDefaultAndReadableDirectory(t *testing.T) {
	c, _ := timeFixture(t, "systemd-timesyncd.service")
	r := TimeRequest{Timezone: "UTC", Servers: []string{"pool.ntp.org"}}
	if err := c.ConfigureTime(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(c.Root, timeServices[0].path)
	info, _ := os.Stat(filepath.Dir(path))
	if info.Mode().Perm() != 0755 {
		t.Fatal("daemon cannot read config directory", info.Mode())
	}
	r.Servers = nil
	if err := c.ConfigureTime(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("defaults not restored", err)
	}
}

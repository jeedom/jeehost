package host

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestHostnameValidation(t *testing.T) {
	for _, name := range []string{"jeedom", "jeedom-luna", "box42", "jeedom.home.arpa", strings.Repeat("a", 63), strings.Repeat("a", 62) + ".b"} {
		if err := (HostnameRequest{name}).Validate(); err != nil {
			t.Fatal(name, err)
		}
	}
	for _, name := range []string{"", " ", "Jeedom Luna", "JEEDOM", "équipement", "-jeedom", "jeedom-", "jeedom..lan", "jeedom._lan", "jeedom.-lan", "jeedom.lan.", "192.168.1.1", "::1", "localhost", "foo.localhost", "localhost.localdomain", "--static", "x\n127.0.0.1 evil", "x;reboot", "$(reboot)", strings.Repeat("a", 64), strings.Repeat("a", 63) + ".b"} {
		if (HostnameRequest{name}).Validate() == nil {
			t.Fatal("invalid hostname accepted", name)
		}
	}
}

func TestHostnamePreservesHostsEntries(t *testing.T) {
	for _, test := range []struct{ before, name, after string }{
		{"# local\n127.0.0.1\tlocalhost\n127.0.1.1\told.lan old alias # box\n::1 localhost ip6-localhost\n192.168.1.2 other old\n", "new.home.arpa", "# local\n127.0.0.1\tlocalhost\n127.0.1.1\tnew.home.arpa new alias\t# box\n::1 localhost ip6-localhost\n192.168.1.2 other old\n"},
		{"127.0.0.1 localhost\n::1 localhost\n", "jeedom", "127.0.0.1 localhost\n::1 localhost\n127.0.1.1\tjeedom\n"},
		{"127.0.1.1\n", "jeedom", "127.0.1.1\tjeedom\n"},
		{"127.0.1.1 old.lan OLD alias\n127.0.1.1 old2\n", "jeedom", "127.0.1.1\tjeedom alias\n127.0.1.1\tjeedom\n"},
	} {
		if got := hostsWithHostname(test.before, test.name); got != test.after {
			t.Fatalf("hosts mismatch:\n%q\nwant:\n%q", got, test.after)
		}
		if got := hostsWithHostname(test.after, test.name); got != test.after {
			t.Fatalf("repeated application changed hosts: %q", got)
		}
	}
}

func hostnameFixture(t *testing.T) (*Controller, string, *string, *string) {
	t.Helper()
	c, _ := timeFixture(t, "systemd-timesyncd.service")
	path := filepath.Join(c.Root, "etc/hosts")
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("127.0.0.1 localhost\n127.0.1.1 old.lan old alias\n::1 localhost\n"), 0640); err != nil {
		t.Fatal(err)
	}
	static, transient := "old.lan", "old-dhcp"
	c.Run = func(ctx context.Context, name string, args ...string) ([]byte, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if name != "hostnamectl" {
			t.Error("unexpected command", name, args)
		}
		if slices.Contains(args, "status") {
			if args[0] == "--static" {
				return []byte(static + "\n"), nil
			}
			return []byte(transient + "\n"), nil
		}
		if !slices.Contains(args, "set-hostname") || !slices.Contains(args, "--no-ask-password") || args[len(args)-2] != "--" {
			t.Error("unsafe command", name, args)
		}
		if slices.Contains(args, "--static") {
			static = args[len(args)-1]
		}
		if slices.Contains(args, "--transient") {
			transient = args[len(args)-1]
		}
		return nil, nil
	}
	return c, path, &static, &transient
}

func TestHostnamePersistsAndAppliesImmediately(t *testing.T) {
	c, path, static, transient := hostnameFixture(t)
	if err := c.ConfigureHostname(context.Background(), HostnameRequest{"jeedom.home.arpa"}); err != nil {
		t.Fatal(err)
	}
	if *static != "jeedom.home.arpa" || *transient != "jeedom.home.arpa" {
		t.Fatal("hostname not applied", *static, *transient)
	}
	data, err := os.ReadFile(path)
	info, statErr := os.Stat(path)
	if err != nil || statErr != nil || info.Mode().Perm() != 0640 || !strings.Contains(string(data), "127.0.1.1\tjeedom.home.arpa jeedom alias") {
		t.Fatal("hosts or permissions incorrect", string(data), err, statErr)
	}
}

func TestHostnameRollsBackPartialFailureAfterCancellation(t *testing.T) {
	c, path, static, transient := hostnameFixture(t)
	before, _ := os.ReadFile(path)
	run := c.Run
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c.Run = func(ctx context.Context, name string, args ...string) ([]byte, error) {
		if slices.Contains(args, "set-hostname") && args[len(args)-1] == "jeedom" {
			*static = "jeedom" // Simulate a partial hostnamectl failure.
			cancel()
			return nil, errors.New("hostname service failed")
		}
		return run(ctx, name, args...)
	}
	if err := c.ConfigureHostname(ctx, HostnameRequest{"jeedom"}); err == nil {
		t.Fatal("hostname failure hidden")
	}
	after, _ := os.ReadFile(path)
	if string(after) != string(before) || *static != "old.lan" || *transient != "old-dhcp" {
		t.Fatal("original state not restored", string(after), *static, *transient)
	}
}

func TestHostnameRejectsInvalidTargetBeforeMutation(t *testing.T) {
	for _, mode := range []string{"invalid-name", "no-systemd", "symlink-hosts", "read-failure"} {
		t.Run(mode, func(t *testing.T) {
			c, path, _, _ := hostnameFixture(t)
			before, _ := os.ReadFile(path)
			name := "jeedom"
			calls := 0
			c.Run = func(context.Context, string, ...string) ([]byte, error) {
				calls++
				return nil, errors.New("hostname service unavailable")
			}
			switch mode {
			case "invalid-name":
				name = "x;reboot"
			case "no-systemd":
				os.RemoveAll(filepath.Join(c.Root, "run/systemd/system"))
			case "symlink-hosts":
				os.Rename(path, path+".original")
				os.Symlink(path+".original", path)
			}
			if err := c.ConfigureHostname(context.Background(), HostnameRequest{name}); err == nil {
				t.Fatal("invalid target accepted")
			}
			after, _ := os.ReadFile(path)
			if string(after) != string(before) || mode != "read-failure" && calls != 0 {
				t.Fatal("mutated after failed validation", string(after), calls)
			}
		})
	}
}

package service

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jeedom/jeehost/internal/config"
	"github.com/jeedom/jeehost/internal/lock"
	"github.com/jeedom/jeehost/internal/tasks"
)

func TestWatchdogDependsOnObservationAndHTTP(t *testing.T) {
	for _, stage := range []string{"observe", "http", "success"} {
		t.Run(stage, func(t *testing.T) {
			sent := false
			err := Cycle(context.Background(), func(context.Context) error {
				if stage == "observe" {
					return errors.New("blocked")
				}
				return nil
			}, func(context.Context) error {
				if stage == "http" {
					return errors.New("blocked")
				}
				return nil
			}, func(string) error { sent = true; return nil })
			if (err == nil) != (stage == "success") || sent != (stage == "success") {
				t.Fatal("false watchdog signal")
			}
		})
	}
}

func TestSystemdNotifyAndInterval(t *testing.T) {
	if os.Getenv("JEEHOST_TEST_NO_UNIX") == "1" {
		t.Skip("Unix sockets prohibited by the local execution sandbox; required in GitHub CI")
	}
	dir, err := os.MkdirTemp("", "jgn-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	p := filepath.Join(dir, "notify")
	l, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: p, Net: "unixgram"})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	t.Setenv("NOTIFY_SOCKET", p)
	if err := Notify("READY=1"); err != nil {
		t.Fatal(err)
	}
	l.SetReadDeadline(time.Now().Add(time.Second))
	b := make([]byte, 128)
	n, _, err := l.ReadFromUnix(b)
	if err != nil || string(b[:n]) != "READY=1" {
		t.Fatalf("%s %v", b[:n], err)
	}
	t.Setenv("WATCHDOG_USEC", "45000000")
	t.Setenv("WATCHDOG_PID", "")
	interval, err := WatchdogInterval()
	if err != nil || interval != 15*time.Second {
		t.Fatal(interval, err)
	}
	t.Setenv("WATCHDOG_USEC", "not-a-duration")
	if _, err := WatchdogInterval(); err == nil {
		t.Fatal("bad watchdog accepted")
	}
}

func TestInstallFixedBinaryAndPreserveExistingConfiguration(t *testing.T) {
	d := t.TempDir()
	source := filepath.Join(d, "original")
	if err := os.WriteFile(source, []byte("test binary"), 0700); err != nil {
		t.Fatal(err)
	}
	i := Installer{BinaryPath: filepath.Join(d, "bin", "jeehost"), UnitPath: filepath.Join(d, "unit", "jeehost.service"), ConfigPath: filepath.Join(d, "etc", "config.json"), StateDir: filepath.Join(d, "state"), RuntimeDir: filepath.Join(d, "run"), Executable: source}
	commands := []string{}
	i.Command = func(ctx context.Context, name string, args ...string) error {
		commands = append(commands, name+" "+strings.Join(args, " "))
		if len(args) > 0 && args[0] == "restart" {
			// Startup recovery must not mark this live installer as interrupted.
			m := tasks.New(i.StateDir, i.RuntimeDir)
			if err := m.Recover(); err != nil {
				return err
			}
			if l, err := lock.Acquire(m.LockPath); !errors.Is(err, lock.ErrBusy) {
				if l != nil {
					l.Close()
				}
				return errors.New("installer released lock too soon")
			}
		}
		return nil
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	c := config.Default()
	c.Web.Address = "127.0.0.1"
	c.Web.Port = l.Addr().(*net.TCPAddr).Port
	l.Close()
	if task, err := i.Install(context.Background(), c); err != nil || task.Status != "succeeded" {
		t.Fatal(task, err)
	}
	wanted := []string{"systemctl daemon-reload", "systemctl enable jeehost.service", "systemctl restart jeehost.service", "systemctl is-active --quiet jeehost.service"}
	if !reflect.DeepEqual(commands, wanted) {
		t.Fatal(commands)
	}
	if err := os.Remove(source); err != nil {
		t.Fatal(err)
	}
	i.Executable = i.BinaryPath
	changed := c
	changed.Web.Port = 1
	if _, err := i.Install(context.Background(), changed); err != nil {
		t.Fatal(err)
	}
	got, err := config.Read(i.ConfigPath)
	if err != nil || got != c {
		t.Fatal("configuration changed", got, err)
	}
	b, err := os.ReadFile(i.BinaryPath)
	if err != nil || string(b) != "test binary" {
		t.Fatal("fixed binary missing")
	}
	i.Command = func(context.Context, string, ...string) error { return errors.New("systemctl failure") }
	if task, err := i.Install(context.Background(), c); err == nil || task.Status != "failed" {
		t.Fatal("startup failure recorded as success", task, err)
	}
}

func TestFullInstallKeepsCurrentDaemon(t *testing.T) {
	d := t.TempDir()
	t.Setenv("PATH", d)
	t.Setenv("JEEHOST_TEST_PID", strconv.Itoa(os.Getpid()))
	show := "#!/bin/sh\nprintf '%s\\n' ActiveState=active UnitFileState=enabled NeedDaemonReload=no MainPID=$JEEHOST_TEST_PID\n"
	if err := os.WriteFile(filepath.Join(d, "systemctl"), []byte(show), 0755); err != nil {
		t.Fatal(err)
	}
	// /proc/self/exe points at the actual running test process, as on the host.
	i := Installer{BinaryPath: "/proc/self/exe", Executable: "/proc/self/exe", UnitPath: filepath.Join(d, "jeehost.service"),
		ConfigPath: filepath.Join(d, "config.json"), StateDir: filepath.Join(d, "state"), RuntimeDir: filepath.Join(d, "run"), ReuseRunning: true}
	c := config.Default()
	if err := config.Save(i.ConfigPath, c); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(i.UnitPath, Unit, 0644); err != nil {
		t.Fatal(err)
	}
	restarts := 0
	i.Command = func(context.Context, string, ...string) error { return nil }
	i.Restart = func(context.Context) error { restarts++; return nil }
	check := func(want int) {
		t.Helper()
		if _, err := i.Install(context.Background(), c); err != nil || restarts != want {
			t.Fatalf("restarts %d, want %d: %v", restarts, want, err)
		}
	}
	check(0)
	if err := os.WriteFile(i.UnitPath, []byte("old unit"), 0644); err != nil {
		t.Fatal(err)
	}
	check(1)
	t.Setenv("JEEHOST_TEST_PID", "0")
	check(2)
}

func TestRestartWaitsLongerThanUnitStartTimeout(t *testing.T) {
	var start string
	for _, line := range strings.Split(string(Unit), "\n") {
		if value, ok := strings.CutPrefix(strings.TrimSpace(line), "TimeoutStartSec="); ok {
			start = value
		}
	}
	d, err := time.ParseDuration(start)
	if err != nil || d != UnitStartTimeout {
		t.Fatalf("TimeoutStartSec=%q diverge de UnitStartTimeout=%s", start, UnitStartTimeout)
	}
	if RestartTimeout <= UnitStartTimeout || RestartTimeout <= CommandTimeout {
		t.Fatal("le redémarrage serait abandonné avant la décision de systemd", RestartTimeout)
	}
	if DefaultInstaller().Restart == nil {
		t.Fatal("l'installation standard redémarre avec le délai ordinaire")
	}
}

func TestRunCommandTimeoutIsPerCall(t *testing.T) {
	started := time.Now()
	if err := RunCommandTimeout(context.Background(), 50*time.Millisecond, "sleep", "5"); err == nil {
		t.Fatal("délai ignoré")
	}
	if time.Since(started) > 3*time.Second {
		t.Fatal("commande non interrompue")
	}
	if err := RunCommandTimeout(context.Background(), 5*time.Second, "true"); err != nil {
		t.Fatal(err)
	}
}

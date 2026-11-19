package service

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jeedom/jeego/internal/config"
	"github.com/jeedom/jeego/internal/lock"
	"github.com/jeedom/jeego/internal/tasks"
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
	if os.Getenv("JEEGO_TEST_NO_UNIX") == "1" {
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
	i := Installer{BinaryPath: filepath.Join(d, "bin", "jeego"), UnitPath: filepath.Join(d, "unit", "jeego.service"), ConfigPath: filepath.Join(d, "etc", "config.json"), StateDir: filepath.Join(d, "state"), RuntimeDir: filepath.Join(d, "run"), Executable: source}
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
	wanted := []string{"systemctl daemon-reload", "systemctl enable jeego.service", "systemctl restart jeego.service", "systemctl is-active --quiet jeego.service"}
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

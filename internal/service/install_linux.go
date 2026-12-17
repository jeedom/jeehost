package service

import (
	"bytes"
	"context"
	_ "embed"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/jeedom/jeehost/internal/atomicfile"
	"github.com/jeedom/jeehost/internal/config"
	"github.com/jeedom/jeehost/internal/host"
	"github.com/jeedom/jeehost/internal/tasks"
)

//go:embed jeehost.service
var Unit []byte

type Installer struct {
	BinaryPath   string
	UnitPath     string
	ConfigPath   string
	StateDir     string
	RuntimeDir   string
	Executable   string
	ReuseRunning bool // install full may retry while Jeehost is supervising the box.
	Command      func(context.Context, string, ...string) error
	// Restart redémarre jeehost.service ; nil passe par Command.
	Restart func(context.Context) error
}

// RestartUnit redémarre jeehost.service avec un délai supérieur à TimeoutStartSec.
func RestartUnit(ctx context.Context) error {
	return RunCommandTimeout(ctx, RestartTimeout, "systemctl", "restart", "jeehost.service")
}

func DefaultInstaller() Installer {
	return Installer{BinaryPath: "/usr/local/bin/jeehost", UnitPath: "/etc/systemd/system/jeehost.service", ConfigPath: config.DefaultPath,
		StateDir: config.DefaultStateDir, RuntimeDir: config.DefaultRuntimeDir, Command: RunCommand, Restart: RestartUnit}
}

// CommandTimeout borne les commandes systemd/APT ordinaires lancées par Jeehost.
const CommandTimeout = 45 * time.Second

// UnitStartTimeout doit rester égal à TimeoutStartSec dans jeehost.service :
// READY n'est notifié qu'après la première observation complète.
const UnitStartTimeout = 60 * time.Second

// RestartTimeout laisse systemd conclure lui-même un démarrage lent avant que
// Jeehost n'abandonne `systemctl restart` (et ne déclenche un retour arrière).
const RestartTimeout = UnitStartTimeout + 30*time.Second

func RunCommand(ctx context.Context, name string, args ...string) error {
	return RunCommandTimeout(ctx, CommandTimeout, name, args...)
}

// RunCommandTimeout exécute une commande avec un délai propre à l'appel.
func RunCommandTimeout(ctx context.Context, timeout time.Duration, name string, args ...string) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s %v : %w", name, args, err)
	}
	return nil
}

func CheckInstall() error {
	if os.Geteuid() != 0 {
		return errors.New("installation du service : exécutez la commande avec sudo ou root")
	}
	v, err := host.OSRelease("/etc/os-release")
	if err != nil {
		return err
	}
	if !host.Supported(v["ID"], v["VERSION_ID"], runtime.GOARCH) {
		return errors.New("installation réservée à Debian 11, 12 ou 13 en amd64/arm64")
	}
	if _, err := os.Stat("/run/systemd/system"); err != nil {
		return errors.New("systemd doit être le gestionnaire de services actif")
	}
	_, err = exec.LookPath("systemctl")
	return err
}

// Install only installs Jeehost. It never installs or changes Docker or Jeedom.
func (i Installer) Install(ctx context.Context, requested config.Config) (tasks.Task, error) {
	if err := requested.Validate(); err != nil {
		return tasks.Task{}, err
	}
	m := tasks.New(i.StateDir, i.RuntimeDir)
	if err := m.Recover(); err != nil {
		return tasks.Task{}, err
	}
	return m.Run(ctx, "install-service", func(ctx context.Context, p *tasks.Progress) error {
		if err := p.Step("Vérification de la configuration et de l'écoute"); err != nil {
			return err
		}
		c, err := config.Read(i.ConfigPath)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("configuration existante conservée ; corrigez-la avant installation : %w", err)
		}
		newConfig := errors.Is(err, os.ErrNotExist)
		if newConfig {
			if _, err := os.Stat(i.ConfigPath + ".last-good"); !errors.Is(err, os.ErrNotExist) {
				return errors.New("configuration principale absente avec un secours existant ; restaurez-la explicitement")
			}
			c = requested
			l, err := net.Listen("tcp", c.Address())
			if err != nil {
				return fmt.Errorf("port indisponible (%s) : %w", c.Address(), err)
			}
			l.Close()
		}
		for _, dir := range []string{filepath.Dir(i.ConfigPath), i.StateDir, i.RuntimeDir} {
			if err := os.MkdirAll(dir, 0700); err != nil {
				return err
			}
			if err := os.Chmod(dir, 0700); err != nil {
				return err
			}
		}
		if newConfig {
			if err := config.Save(i.ConfigPath, c); err != nil {
				return err
			}
		}
		if err := p.Step("Installation du binaire dans son chemin permanent"); err != nil {
			return err
		}
		source := i.Executable
		if source == "" {
			source, err = os.Executable()
			if err != nil {
				return err
			}
		}
		binary, err := os.ReadFile(source)
		if err != nil {
			return err
		}
		if len(binary) == 0 {
			return errors.New("binaire vide")
		}
		current, _ := os.ReadFile(i.BinaryPath)
		binaryChanged := !bytes.Equal(current, binary)
		if binaryChanged {
			if err := atomicfile.Write(i.BinaryPath, binary, 0755); err != nil {
				return err
			}
		}
		if err := p.Step("Enregistrement du service systemd"); err != nil {
			return err
		}
		current, _ = os.ReadFile(i.UnitPath)
		if bytes.Equal(current, Unit) {
			if i.ReuseRunning && !newConfig && !binaryChanged && runningInstalledService(ctx, i.BinaryPath) {
				return p.Step("Service Jeehost déjà installé, activé et actif")
			}
		} else {
			if err := atomicfile.Write(i.UnitPath, Unit, 0644); err != nil {
				return err
			}
		}
		if err := i.Command(ctx, "systemctl", "daemon-reload"); err != nil {
			return err
		}
		if err := i.Command(ctx, "systemctl", "enable", "jeehost.service"); err != nil {
			return err
		}
		if err := p.Step("Fichiers installés ; démarrage du service"); err != nil {
			return err
		}
		// Keep the common lock through startup. The new daemon sees it and
		// leaves this live CLI task alone during its recovery pass.
		restart := i.Restart
		if restart == nil {
			restart = func(ctx context.Context) error { return i.Command(ctx, "systemctl", "restart", "jeehost.service") }
		}
		if err := restart(ctx); err != nil {
			return err
		}
		if err := i.Command(ctx, "systemctl", "is-active", "--quiet", "jeehost.service"); err != nil {
			return err
		}
		return p.Step("Service installé, activé au démarrage et actif")
	})
}

// A matching file on disk can still belong to a different generation than
// systemd's process (for example after an interrupted binary replacement).
func runningInstalledService(ctx context.Context, path string) bool {
	ctx, cancel := context.WithTimeout(ctx, CommandTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, "systemctl", "show", "jeehost.service",
		"--property=ActiveState,UnitFileState,NeedDaemonReload,MainPID").Output()
	if err != nil {
		return false
	}
	properties := make(map[string]string)
	for line := range strings.SplitSeq(string(out), "\n") {
		key, value, _ := strings.Cut(line, "=")
		properties[key] = value
	}
	pid, err := strconv.Atoi(properties["MainPID"])
	if err != nil || pid <= 0 || properties["ActiveState"] != "active" ||
		properties["UnitFileState"] != "enabled" || properties["NeedDaemonReload"] != "no" {
		return false
	}
	installed, err := os.Stat(path)
	if err != nil {
		return false
	}
	running, err := os.Stat(filepath.Join("/proc", strconv.Itoa(pid), "exe"))
	return err == nil && os.SameFile(installed, running)
}

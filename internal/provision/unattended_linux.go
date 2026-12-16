package provision

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jeedom/jeego/internal/atomicfile"
)

// Loaded after 99zz-jeedom-security-upgrades on factory images. Leave the
// image configuration and the timers shared with other APT jobs in place.
const unattendedConfig = "etc/apt/apt.conf.d/99zz-jeego-security-upgrades"
const unattendedOff = `// Jeego
APT::Periodic::Unattended-Upgrade "0";
Unattended-Upgrade::InstallOnShutdown "false";
`

func unattendedPolicy(codename, machine string) string {
	policy := fmt.Sprintf(`// Jeego
APT::Periodic::Enable "1";
APT::Periodic::Update-Package-Lists "1";
APT::Periodic::Unattended-Upgrade "1";
// APT appends list entries. Replace both origin lists, keep local exclusions.
#clear Unattended-Upgrade::Allowed-Origins;
#clear Unattended-Upgrade::Origins-Pattern;
Unattended-Upgrade::Origins-Pattern {
    "origin=Debian,codename=%[1]s,label=Debian-Security";
    "origin=Debian,codename=%[1]s-security,label=Debian-Security";
};
Unattended-Upgrade::Automatic-Reboot "false";
Unattended-Upgrade::Automatic-Reboot-WithUsers "false";
Unattended-Upgrade::InstallOnShutdown "false";
Unattended-Upgrade::Remove-Unused-Kernel-Packages "false";
Unattended-Upgrade::Remove-New-Unused-Dependencies "false";
Unattended-Upgrade::Remove-Unused-Dependencies "false";
`, codename)
	switch machine {
	case "Luna", "Atlas", "Smart":
		policy += `Unattended-Upgrade::Package-Blacklist {
    "linux-image-";
    "linux-headers-";
    "linux-modules-";
    "linux-dtb-";
    "flash-kernel$";
};
`
	}
	return policy
}

type UnattendedStatus struct {
	Enabled bool       `json:"enabled"`
	Active  bool       `json:"active"`
	LastRun *time.Time `json:"last_run,omitempty"`
	Updated *int       `json:"updated,omitempty"`
}

func (m Maintainer) unattendedState(ctx context.Context) (UnattendedStatus, error) {
	var status UnattendedStatus
	out, err := m.command(ctx, 3*time.Second, "apt-config", "shell", "Periodic", "APT::Periodic::Enable", "Upgrade", "APT::Periodic::Unattended-Upgrade", "Lists", "APT::Periodic::Update-Package-Lists")
	if err != nil {
		return status, errors.New("lecture de la configuration APT impossible")
	}
	values := map[string]string{"Periodic": "1"}
	for _, line := range strings.Split(string(out), "\n") {
		if key, value, ok := strings.Cut(line, "="); ok {
			values[key] = strings.Trim(value, "'")
		}
	}
	status.Enabled = values["Upgrade"] != "" && values["Upgrade"] != "0"
	if !status.Enabled || values["Periodic"] == "0" || values["Lists"] == "" || values["Lists"] == "0" {
		return status, nil
	}
	binary, err := os.Stat(filepath.Join(m.Root, "usr/bin/unattended-upgrade"))
	if errors.Is(err, os.ErrNotExist) {
		return status, nil
	}
	if err != nil || !binary.Mode().IsRegular() || binary.Mode().Perm()&0111 == 0 {
		return status, errors.New("commande unattended-upgrade inaccessible")
	}
	out, err = m.command(ctx, 3*time.Second, "systemctl", "show", "--property=ActiveState,UnitFileState", "apt-daily.timer", "apt-daily-upgrade.timer")
	if err != nil {
		return status, errors.New("lecture des planifications APT impossible")
	}
	lines := strings.Split(string(out), "\n")
	active, enabled := 0, 0
	for _, line := range lines {
		switch line {
		case "ActiveState=active":
			active++
		case "UnitFileState=enabled":
			enabled++
		}
	}
	status.Active = active == 2 && enabled == 2
	return status, nil
}

func (m Maintainer) UnattendedStatus(ctx context.Context) (UnattendedStatus, error) {
	status, err := m.unattendedState(ctx)
	if stamp, statErr := os.Stat(filepath.Join(m.Root, "var/lib/apt/periodic/upgrade-stamp")); statErr == nil {
		last := stamp.ModTime()
		status.LastRun = &last
		status.Updated = m.unattendedCount(last)
	}
	return status, err
}

func (m Maintainer) SetUnattended(ctx context.Context, enabled bool, machine string, step func(string) error) error {
	codename, err := m.packagePlatform()
	if err != nil {
		return err
	}
	path := filepath.Join(m.Root, unattendedConfig)
	// Package setup may create 20auto-upgrades. Remain disabled until both
	// setup and timer activation have succeeded, even on a partial installation.
	if err = step("Préparation du réglage des mises à jour automatiques APT"); err != nil {
		return err
	}
	if err = atomicfile.Write(path, []byte(unattendedOff), 0644); err != nil {
		return err
	}
	if enabled {
		if err = m.ensurePackages(ctx, "des mises à jour automatiques", []string{"unattended-upgrades"}, step); err != nil {
			return err
		}
		if err = step("Activation des correctifs de sécurité Debian"); err != nil {
			return err
		}
		if _, err = m.command(ctx, time.Minute, "systemctl", "enable", "--now", "apt-daily.timer", "apt-daily-upgrade.timer"); err != nil {
			return errors.New("activation des planifications APT impossible")
		}
		if err = atomicfile.Write(path, []byte(unattendedPolicy(codename, machine)), 0644); err != nil {
			return err
		}
	}
	status, err := m.unattendedState(ctx)
	if err != nil || status.Enabled != enabled || status.Active != enabled {
		if err == nil {
			err = errors.New("le réglage des mises à jour automatiques n’a pas été appliqué par APT")
		}
		if enabled {
			return errors.Join(err, atomicfile.Write(path, []byte(unattendedOff), 0644))
		}
		return err
	}
	if enabled {
		return step("Mises à jour de sécurité automatiques activées")
	}
	return step("Mises à jour automatiques désactivées")
}

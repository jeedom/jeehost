package provision

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jeedom/jeehost/internal/atomicfile"
)

// Loaded after 99zz-jeedom-security-upgrades on factory images. Leave the
// image configuration and the timers shared with other APT jobs in place.
const unattendedConfig = "etc/apt/apt.conf.d/99zz-jeehost-security-upgrades"
const unattendedOff = `// Jeehost
APT::Periodic::Unattended-Upgrade "0";
Unattended-Upgrade::InstallOnShutdown "false";
`

func unattendedPolicy(codename, machine string) string {
	policy := fmt.Sprintf(`// Jeehost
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
	Frequency             string     `json:"frequency"`
	Enabled               bool       `json:"enabled"`
	Active                bool       `json:"active"`
	LastUpdate            *time.Time `json:"last_update,omitempty"`
	ListsOverdue          bool       `json:"lists_overdue"`
	RunOverdue            bool       `json:"run_overdue"`
	RebootRequired        bool       `json:"reboot_required"`
	RestartCheckAvailable bool       `json:"restart_check_available"`
	LastRun               *time.Time `json:"last_run,omitempty"`
	Updated               *int       `json:"updated,omitempty"`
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

func (m Maintainer) updateTime(path string) *time.Time {
	info, err := os.Stat(filepath.Join(m.Root, path))
	if err != nil || !info.Mode().IsRegular() {
		return nil
	}
	stamp := info.ModTime()
	return &stamp
}

func unattendedDeadline(last time.Time, frequency string) time.Time {
	switch frequency {
	case "weekly":
		return last.AddDate(0, 0, 3*7)
	case "monthly":
		limit := last.AddDate(0, 3, 0)
		// AddDate rolls e.g. November 30 into March. Stop at the end of February.
		if limit.Day() < last.Day() {
			return limit.AddDate(0, 0, -limit.Day())
		}
		return limit
	default:
		return last.AddDate(0, 0, 3)
	}
}

// UnattendedHealth omits APT history, which is only needed on the details page.
func (m Maintainer) UnattendedHealth(ctx context.Context) (UnattendedStatus, error) {
	status, err := m.unattendedState(ctx)
	status.Frequency = m.unattendedFrequency(status.Enabled)
	status.RebootRequired = m.RebootRequired()
	status.RestartCheckAvailable = m.updateTime("usr/sbin/needrestart") != nil
	status.LastUpdate = m.updateTime("var/lib/apt/periodic/update-stamp")
	status.LastRun = m.updateTime("var/lib/apt/periodic/upgrade-stamp")
	if status.Enabled && err == nil {
		// Allow a first run on both Jeehost-managed and factory images.
		var since *time.Time
		for _, name := range []string{unattendedConfig, "etc/apt/apt.conf.d/99zz-jeedom-security-upgrades", "etc/apt/apt.conf.d/20auto-upgrades"} {
			if since = m.updateTime(name); since != nil {
				break
			}
		}
		// Factory APT files can predate the first boot by several months.
		if prepared := m.updateTime("var/lib/jeehost-image/prepared"); prepared != nil && (since == nil || prepared.After(*since)) {
			since = prepared
		}
		now := time.Now()
		overdue := func(last *time.Time, frequency string) bool {
			if last == nil {
				last = since
			}
			return last != nil && !now.Before(unattendedDeadline(*last, frequency))
		}
		status.ListsOverdue = overdue(status.LastUpdate, "daily")
		last := status.LastRun
		// A shorter schedule starts its own grace period. A change to the
		// upgrade timer never resets the independent daily index check.
		if changed := m.updateTime(unattendedTimer); changed != nil && (last == nil || changed.After(*last)) {
			last = changed
			if since != nil && since.After(*last) {
				last = since
			}
		}
		status.RunOverdue = overdue(last, status.Frequency)
	}
	return status, err
}

func (m Maintainer) UnattendedStatus(ctx context.Context) (UnattendedStatus, error) {
	status, err := m.UnattendedHealth(ctx)
	if status.LastRun != nil {
		status.Updated = m.unattendedCount(*status.LastRun)
	}
	return status, err
}

// InstallRestartCheck completes existing installations without rewriting APT policy.
func (m Maintainer) InstallRestartCheck(ctx context.Context, step func(string) error) error {
	status, err := m.unattendedState(ctx)
	if err != nil {
		return err
	}
	if !status.Enabled {
		return errors.New("les mises à jour automatiques ne sont pas activées")
	}
	return m.ensurePackages(ctx, "du diagnostic de redémarrage", []string{"needrestart"}, step)
}

// PendingRestart runs only in the background. Batch mode never restarts services.
// Keep the result as a single flag, without exposing process or session names.
func (m Maintainer) PendingRestart(ctx context.Context) (bool, error) {
	out, err := m.command(ctx, time.Minute, "/usr/sbin/needrestart", "-b")
	if err != nil {
		return false, err
	}
	for _, line := range strings.Split(string(out), "\n") {
		switch line {
		case "NEEDRESTART-KSTA: 2", "NEEDRESTART-KSTA: 3", "NEEDRESTART-UCSTA: 2":
			return true, nil
		}
		if strings.HasPrefix(line, "NEEDRESTART-SVC: ") || strings.HasPrefix(line, "NEEDRESTART-SESS: ") {
			return true, nil
		}
	}
	return false, nil
}

func (m Maintainer) SetUnattended(ctx context.Context, enabled bool, machine string, step func(string) error) error {
	codename, err := m.packagePlatform()
	if err != nil {
		return err
	}
	path := filepath.Join(m.Root, unattendedConfig)
	// Pick the initial schedule before package setup changes the APT state.
	if enabled && m.firstUnattendedSetup() {
		state, err := m.unattendedState(ctx)
		if err != nil {
			return err
		}
		if !state.Enabled {
			if err := m.SetUnattendedFrequency(ctx, "monthly"); err != nil {
				return err
			}
		}
	}
	// Package setup may create 20auto-upgrades. Remain disabled until both
	// setup and timer activation have succeeded, even on a partial installation.
	if err = step("Préparation du réglage des mises à jour automatiques APT"); err != nil {
		return err
	}
	if err = atomicfile.Write(path, []byte(unattendedOff), 0644); err != nil {
		return err
	}
	if enabled {
		if err = m.ensurePackages(ctx, "des mises à jour automatiques", []string{"needrestart", "unattended-upgrades"}, step); err != nil {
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

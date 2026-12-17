package provision

import (
	"context"
	"errors"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/jeedom/jeehost/internal/host"
)

// CellularPackages is an allow-list, never a package name supplied by an API client.
var CellularPackages = []string{"modemmanager", "usb-modeswitch", "usb-modeswitch-data", "ppp"}

// EnsureCellular is opt-in and must run under the caller's common operation lock.
// Do not install or start NetworkManager on a host owned by another network stack.
func (m Maintainer) EnsureCellular(ctx context.Context, step func(string) error) error {
	if _, err := m.packagePlatform(); err != nil {
		return err
	}
	if _, err := m.command(ctx, 10*time.Second, "systemctl", "is-active", "--quiet", "NetworkManager.service"); err != nil {
		return errors.New("installez ou activez NetworkManager depuis Réseau avant la prise en charge 4G")
	}
	if err := m.ensurePackages(ctx, "4G", CellularPackages, step); err != nil {
		return err
	}
	if _, err := m.command(ctx, time.Minute, "systemctl", "enable", "--now", "ModemManager.service"); err != nil {
		return err
	}
	return step("Prise en charge 4G installée ; recherchez puis configurez le modem")
}

// Installing the network stack never starts it here: the network controller
// owns the runtime mask, imported profiles and decision to wait for a reboot.
func (m Maintainer) EnsureNetworkManager(ctx context.Context, step func(string) error) error {
	return m.ensurePackages(ctx, "NetworkManager", []string{"network-manager", "wpasupplicant", "iproute2"}, step)
}

func (m Maintainer) packagePlatform() (string, error) {
	v, err := host.OSRelease(filepath.Join(m.Root, "etc/os-release"))
	if err != nil {
		return "", err
	}
	if !host.Supported(v["ID"], v["VERSION_ID"], runtime.GOARCH) {
		return "", errors.New("installation réservée à Debian 11/12/13 amd64/arm64")
	}
	codename, _, err := EngineVersion(v["VERSION_ID"])
	return codename, err
}

func (m Maintainer) ensurePackages(ctx context.Context, label string, names []string, step func(string) error) error {
	return m.ensurePackagesReplacing(ctx, label, names, nil, step)
}

// Only explicit migrations may replace a fixed list of conflicting packages.
// All ordinary dependency installations retain the no-removal policy.
func (m Maintainer) ensurePackagesReplacing(ctx context.Context, label string, names, replacements []string, step func(string) error) error {
	codename, err := m.packagePlatform()
	if err != nil {
		return err
	}
	if err = step("Vérification des dépendances " + label); err != nil {
		return err
	}
	out, err := m.command(ctx, time.Minute, "dpkg-query", "-W", "-f=${binary:Package}\t${db:Status-Status}\n")
	if err != nil {
		return err
	}
	installed := map[string]bool{}
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Split(line, "\t")
		if len(fields) == 2 {
			installed[strings.Split(fields[0], ":")[0]] = fields[1] == "installed"
		}
	}
	missing := []string{}
	for _, name := range names {
		if !installed[name] {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		if err = step("Installation des dépendances " + label + " : " + strings.Join(missing, ", ")); err != nil {
			return err
		}
		if _, err = m.command(ctx, 5*time.Minute, "apt-get", "-o", "DPkg::Lock::Timeout=60", "-o", "Acquire::Retries=2", "-o", "APT::Update::Error-Mode=any", "update"); err != nil {
			return err
		}
		policy, err := m.command(ctx, time.Minute, "apt-cache", "policy")
		if err != nil {
			return err
		}
		if err = ValidateAPTPolicy(string(policy), codename); err != nil {
			return err
		}
		args := []string{"--no-install-recommends", "--no-upgrade", "install"}
		if len(replacements) == 0 {
			args = append([]string{"--no-remove"}, args...)
		} else {
			args = append([]string{"-o", "APT::Get::Purge=false", "-o", "APT::Get::AutomaticRemove=false"}, args...)
		}
		args = append(args, missing...)
		plan, err := m.command(ctx, 2*time.Minute, "apt-get", append([]string{"--simulate"}, args...)...)
		if err != nil {
			return err
		}
		for _, line := range strings.Split(string(plan), "\n") {
			if strings.HasPrefix(line, "Purg ") {
				return errors.New("APT propose une purge ; installation refusée")
			}
			if strings.HasPrefix(line, "Remv ") {
				fields := strings.Fields(line)
				allowed := false
				if len(fields) >= 2 {
					name := strings.Split(fields[1], ":")[0]
					for _, replacement := range replacements {
						allowed = allowed || name == replacement
					}
				}
				if !allowed {
					return errors.New("APT propose une suppression non autorisée ; installation refusée")
				}
			}
		}
		args = append([]string{"-o", "DPkg::Lock::Timeout=60", "-o", "Dpkg::Options::=--force-confdef", "-o", "Dpkg::Options::=--force-confold", "--yes"}, args...)
		if _, err = m.command(ctx, 15*time.Minute, "apt-get", args...); err != nil {
			return err
		}
	}
	return nil
}

// EnsureHotspot only installs fixed dependencies; NetworkManager owns dnsmasq/NAT.
func (m Maintainer) EnsureHotspot(ctx context.Context, step func(string) error) error {
	if err := m.ensurePackages(ctx, "hotspot", []string{"dnsmasq-base", "nftables", "iw"}, step); err != nil {
		return err
	}
	return step("Prise en charge du hotspot installée ; aucun redémarrage nécessaire")
}

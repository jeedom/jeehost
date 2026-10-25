package provision

import (
	"context"
	"errors"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/jeedom/jeego/internal/host"
)

// CellularPackages is an allow-list, never a package name supplied by an API client.
var CellularPackages = []string{"modemmanager", "usb-modeswitch", "usb-modeswitch-data", "ppp"}

// EnsureCellular is opt-in and must run under the caller's common operation lock.
// Do not install or start NetworkManager on a host owned by another network stack.
func (m Maintainer) EnsureCellular(ctx context.Context, step func(string) error) error {
	v, err := host.OSRelease(filepath.Join(m.Root, "etc/os-release"))
	if err != nil {
		return err
	}
	if !host.Supported(v["ID"], v["VERSION_ID"], runtime.GOARCH) {
		return errors.New("prise en charge 4G réservée à Debian 11/12/13 amd64/arm64")
	}
	if _, err = m.command(ctx, 10*time.Second, "systemctl", "is-active", "--quiet", "NetworkManager.service"); err != nil {
		return errors.New("NetworkManager actif est requis ; aucune installation ni migration du gestionnaire réseau effectuée")
	}
	if err = step("Vérification des dépendances 4G ; gestionnaire réseau existant conservé"); err != nil {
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
	for _, name := range CellularPackages {
		if !installed[name] {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		if err = step("Installation des dépendances 4G : " + strings.Join(missing, ", ")); err != nil {
			return err
		}
		if _, err = m.command(ctx, 5*time.Minute, "apt-get", "-o", "DPkg::Lock::Timeout=60", "-o", "Acquire::Retries=2", "-o", "APT::Update::Error-Mode=any", "update"); err != nil {
			return err
		}
		policy, err := m.command(ctx, time.Minute, "apt-cache", "policy")
		if err != nil {
			return err
		}
		codename, _, err := EngineVersion(v["VERSION_ID"])
		if err != nil {
			return err
		}
		if err = ValidateAPTPolicy(string(policy), codename); err != nil {
			return err
		}
		args := append([]string{"--no-remove", "--no-install-recommends", "--no-upgrade", "install"}, missing...)
		plan, err := m.command(ctx, 2*time.Minute, "apt-get", append([]string{"--simulate"}, args...)...)
		if err != nil {
			return err
		}
		for _, line := range strings.Split(string(plan), "\n") {
			if strings.HasPrefix(line, "Remv ") {
				return errors.New("APT propose des suppressions ; installation 4G refusée")
			}
		}
		args = append([]string{"-o", "DPkg::Lock::Timeout=60", "-o", "Dpkg::Options::=--force-confdef", "-o", "Dpkg::Options::=--force-confold", "--yes"}, args...)
		if _, err = m.command(ctx, 15*time.Minute, "apt-get", args...); err != nil {
			return err
		}
	}
	if _, err = m.command(ctx, time.Minute, "systemctl", "enable", "--now", "ModemManager.service"); err != nil {
		return err
	}
	return step("Prise en charge 4G installée ; recherchez puis configurez le modem")
}

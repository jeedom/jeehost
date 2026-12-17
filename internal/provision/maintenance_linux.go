package provision

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/jeedom/jeehost/internal/host"
)

type PackageUpdate struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

type Maintainer struct {
	Root string
	Run  Runner
}

func DefaultMaintainer() Maintainer { return Maintainer{Root: "/", Run: Command} }

func (m Maintainer) command(ctx context.Context, timeout time.Duration, name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	out, err := m.Run(ctx, name, args...)
	if err != nil {
		return nil, errors.New(name + " en échec ou délai dépassé ; consultez les journaux APT/dpkg, aucun verrou supprimé")
	}
	return out, nil
}

// APT uses the installed sources as-is. Refuse another Debian codename instead
// of allowing a sources.list pointing at the next release to upgrade the OS.
func ValidateAPTPolicy(policy, codename string) error {
	seen := false
	for _, line := range strings.Split(policy, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "release ") {
			continue
		}
		fields := map[string]string{}
		for _, pair := range strings.Split(strings.TrimPrefix(line, "release "), ",") {
			k, v, _ := strings.Cut(strings.TrimSpace(pair), "=")
			fields[k] = v
		}
		if strings.HasPrefix(fields["o"], "Debian") {
			if fields["n"] != codename && !strings.HasPrefix(fields["n"], codename+"-") {
				return errors.New("dépôt Debian d'une autre distribution détecté ; corrigez les sources APT avant maintenance")
			}
			seen = true
		}
	}
	if !seen {
		return errors.New("origine Debian et distribution des dépôts impossibles à vérifier")
	}
	return nil
}

var packageLine = regexp.MustCompile(`^Inst ([a-zA-Z0-9][a-zA-Z0-9+.:_-]*) (?:\[[^\]]+\] )?\(([^ )]+)`)

func (m Maintainer) Check(ctx context.Context, step func(string) error) ([]PackageUpdate, error) {
	v, err := host.OSRelease(filepath.Join(m.Root, "etc/os-release"))
	if err != nil {
		return nil, err
	}
	if !host.Supported(v["ID"], v["VERSION_ID"], runtime.GOARCH) {
		return nil, errors.New("maintenance réservée à Debian 11/12/13 amd64/arm64")
	}
	codename, _, err := EngineVersion(v["VERSION_ID"])
	if err != nil {
		return nil, err
	}
	if err = step("Actualisation APT ; attente des verrous jusqu'à 60 s, aucune migration Debian"); err != nil {
		return nil, err
	}
	if _, err = m.command(ctx, 5*time.Minute, "apt-get", "-o", "DPkg::Lock::Timeout=60", "-o", "Acquire::Retries=2", "-o", "APT::Update::Error-Mode=any", "update"); err != nil {
		return nil, err
	}
	policy, err := m.command(ctx, time.Minute, "apt-cache", "policy")
	if err != nil {
		return nil, err
	}
	if err = ValidateAPTPolicy(string(policy), codename); err != nil {
		return nil, err
	}
	out, err := m.command(ctx, 2*time.Minute, "apt-get", "--simulate", "--no-remove", "upgrade")
	if err != nil {
		return nil, err
	}
	packages := []PackageUpdate{}
	for _, line := range strings.Split(string(out), "\n") {
		if strings.HasPrefix(line, "Remv ") {
			return nil, errors.New("APT propose des suppressions ; opération refusée")
		}
		if strings.HasPrefix(line, "Inst ") {
			match := packageLine.FindStringSubmatch(line)
			if match == nil {
				return nil, errors.New("plan APT non reconnu")
			}
			packages = append(packages, PackageUpdate{Name: match[1], Version: match[2]})
		}
	}
	return packages, nil
}

func (m Maintainer) Upgrade(ctx context.Context, step func(string) error) error {
	if err := step("Mise à jour des paquets hôte ; Docker et Jeedom peuvent être interrompus. Configurations conservées."); err != nil {
		return err
	}
	// upgrade does not remove packages or install new dependencies. Held packages
	// remain held. Never dist-upgrade, autoremove, dpkg --force or reboot here.
	_, err := m.command(ctx, 35*time.Minute, "apt-get", "-o", "DPkg::Lock::Timeout=60", "-o", "Dpkg::Options::=--force-confdef", "-o", "Dpkg::Options::=--force-confold", "--yes", "--no-remove", "upgrade")
	return err
}

func (m Maintainer) RebootRequired() bool {
	_, err := os.Stat(filepath.Join(m.Root, "var/run/reboot-required"))
	return err == nil
}

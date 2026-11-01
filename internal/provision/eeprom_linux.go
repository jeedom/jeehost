package provision

import (
	"context"
	"errors"
	"strings"
	"time"
)

// EEPROMPackage separates repository freshness from the locally bundled firmware.
type EEPROMPackage struct {
	Installed string    `json:"installed,omitempty"`
	Candidate string    `json:"candidate,omitempty"`
	Available bool      `json:"available"`
	Held      bool      `json:"held"`
	CheckedAt time.Time `json:"checked_at"`
	Error     string    `json:"error,omitempty"`
}

// CheckEEPROM refreshes indexes, validates the existing distribution policy and
// simulates only the official package's upgrade. It never runs an OS upgrade.
// Callers hold the common operation lock, including for this APT index refresh.
func (m Maintainer) CheckEEPROM(ctx context.Context, step func(string) error) (EEPROMPackage, error) {
	var r EEPROMPackage
	codename, err := m.packagePlatform()
	if err != nil {
		return r, err
	}
	if err = step("Vérification APT du paquet rpi-eeprom ; aucune mise à jour système"); err != nil {
		return r, err
	}
	if _, err = m.command(ctx, 5*time.Minute, "apt-get", "-o", "DPkg::Lock::Timeout=60", "-o", "Acquire::Retries=2", "-o", "APT::Update::Error-Mode=any", "update"); err != nil {
		return r, err
	}
	policy, err := m.command(ctx, time.Minute, "apt-cache", "policy")
	if err != nil {
		return r, err
	}
	if err = ValidateAPTPolicy(string(policy), codename); err != nil {
		return r, err
	}
	out, err := m.command(ctx, time.Minute, "apt-cache", "policy", "rpi-eeprom")
	if err != nil {
		return r, err
	}
	for _, line := range strings.Split(string(out), "\n") {
		key, value, ok := strings.Cut(strings.TrimSpace(line), ":")
		if ok {
			switch key {
			case "Installed":
				r.Installed = strings.TrimSpace(value)
			case "Candidate":
				r.Candidate = strings.TrimSpace(value)
			}
		}
	}
	if r.Installed == "" || r.Candidate == "" || r.Installed == "(none)" || r.Candidate == "(none)" {
		return r, errors.New("version APT rpi-eeprom inconnue ou paquet non installé")
	}
	holds, err := m.command(ctx, time.Minute, "apt-mark", "showhold")
	if err != nil {
		return r, err
	}
	for _, name := range strings.Fields(string(holds)) {
		if strings.Split(name, ":")[0] == "rpi-eeprom" {
			r.Held = true
		}
	}
	// dpkg comparison handles epochs/revisions, unlike lexical ordering.
	if r.Candidate != r.Installed {
		if _, err = m.command(ctx, 10*time.Second, "dpkg", "--compare-versions", r.Candidate, "gt", r.Installed); err != nil {
			return r, errors.New("candidat APT inférieur ou comparaison impossible ; aucun downgrade autorisé")
		}
		r.Available = true
	}
	if r.Available && !r.Held {
		out, err = m.command(ctx, 2*time.Minute, "apt-get", "--simulate", "--no-remove", "--only-upgrade", "install", "rpi-eeprom")
		if err != nil {
			return r, err
		}
		if err = validateEEPROMPlan(string(out), string(holds)); err != nil {
			return r, err
		}
	}
	r.CheckedAt = time.Now().UTC()
	return r, nil
}

func validateEEPROMPlan(plan, holds string) error {
	for _, line := range strings.Split(plan, "\n") {
		if strings.HasPrefix(line, "Remv ") || strings.HasPrefix(line, "Purg ") {
			return errors.New("APT propose une suppression ; préparation EEPROM refusée")
		}
		if strings.HasPrefix(line, "Inst ") {
			match := packageLine.FindStringSubmatch(line)
			if match == nil {
				return errors.New("plan APT EEPROM non reconnu")
			}
			for _, held := range strings.Fields(holds) {
				if strings.Split(held, ":")[0] == strings.Split(match[1], ":")[0] {
					return errors.New("une dépendance EEPROM est figée par APT")
				}
			}
		}
	}
	return nil
}

func (m Maintainer) UpgradeEEPROM(ctx context.Context, step func(string) error) (string, error) {
	// Revalidate immediately before installation, retaining apt/dpkg locks and holds.
	r, err := m.CheckEEPROM(ctx, step)
	if err != nil {
		return "", err
	}
	if r.Held {
		return "", errors.New("paquet rpi-eeprom figé par APT")
	}
	if !r.Available {
		return r.Installed, nil
	}
	if err = step("Actualisation ciblée de rpi-eeprom et de ses dépendances ; configuration conservée"); err != nil {
		return "", err
	}
	_, err = m.command(ctx, 15*time.Minute, "apt-get", "-o", "DPkg::Lock::Timeout=60", "-o", "Dpkg::Options::=--force-confdef", "-o", "Dpkg::Options::=--force-confold", "--yes", "--no-remove", "--only-upgrade", "install", "rpi-eeprom")

	if err != nil {
		return "", err
	}
	installed, err := m.command(ctx, time.Minute, "dpkg-query", "-W", "-f=${db:Status-Status}\t${Version}\n", "rpi-eeprom")
	if err != nil {
		return "", err
	}
	fields := strings.Fields(string(installed))
	if len(fields) != 2 || fields[0] != "installed" || fields[1] != r.Candidate {
		return "", errors.New("version installée de rpi-eeprom différente du candidat vérifié")
	}
	return r.Candidate, nil
}

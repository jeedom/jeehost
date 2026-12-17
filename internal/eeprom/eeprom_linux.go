// Package eeprom manages deferred Raspberry Pi bootloader updates. All work is
// run by tasks.Manager under Jeehost's cross-process operation lock.
package eeprom

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jeedom/jeehost/internal/atomicfile"
	"github.com/jeedom/jeehost/internal/provision"
	"github.com/jeedom/jeehost/internal/tasks"
)

type Plan struct {
	USBTarget string            `json:"usb_target,omitempty"`
	Config    map[string]string `json:"config,omitempty"`
	BootID    string            `json:"boot_id"`
	Before    int64             `json:"before"`
	Target    int64             `json:"target"`
	External  bool              `json:"external,omitempty"`
}
type Status struct {
	USBCurrent       string                  `json:"usb_current,omitempty"`
	USBAvailable     string                  `json:"usb_available,omitempty"`
	ServiceGuard     bool                    `json:"service_guard,omitempty"`
	Model            string                  `json:"model"`
	Status           string                  `json:"status"`
	Current          int64                   `json:"current,omitempty"`
	Available        int64                   `json:"available,omitempty"`
	Channel          string                  `json:"channel,omitempty"`
	PackageAttemptAt time.Time               `json:"package_attempt_at"`
	CheckedAt        time.Time               `json:"checked_at"`
	Package          provision.EEPROMPackage `json:"package"`
	Stale            bool                    `json:"stale"`
	RebootRequired   bool                    `json:"reboot_required"`
	Protection       string                  `json:"protection,omitempty"`
	Error            string                  `json:"error,omitempty"`
	Plan             *Plan                   `json:"plan,omitempty"`
}
type Manager struct {
	Tasks           *tasks.Manager
	Root, StatePath string
	Run             provision.Runner
	LookPath        func(string) (string, error)
	Now             func() time.Time
	Blocked         func() bool
}

func New(t *tasks.Manager) *Manager {
	return &Manager{Tasks: t, Root: "/", StatePath: filepath.Join(filepath.Dir(t.Dir), "eeprom.json"), Run: provision.Command, LookPath: exec.LookPath, Now: func() time.Time { return time.Now().UTC() }}
}
func (m *Manager) path(p string) string { return filepath.Join(m.Root, p) }
func (m *Manager) read(p string) string {
	b, _ := os.ReadFile(m.path(p))
	return strings.TrimSpace(strings.TrimRight(string(b), "\x00"))
}
func (m *Manager) exists(p string) bool { _, err := os.Stat(m.path(p)); return err == nil }
func (m *Manager) hardware() (string, bool) {
	model := m.read("sys/firmware/devicetree/base/model")
	compatible := m.read("sys/firmware/devicetree/base/compatible")
	if model == "" {
		model = m.read("proc/device-tree/model")
		compatible = m.read("proc/device-tree/compatible")
	}
	if !strings.HasPrefix(model, "Raspberry Pi ") || !strings.Contains(compatible, "raspberrypi,") {
		return "", false
	}
	// Compute Modules need a separately qualified carrier/boot path, so never
	// enable their special flags automatically. Pi 3/Zero do not have this EEPROM.
	supported := false
	for _, prefix := range []string{"Raspberry Pi 4 Model B", "Raspberry Pi 5 Model B", "Raspberry Pi 400", "Raspberry Pi 500"} {
		supported = supported || strings.HasPrefix(model, prefix)
	}
	return model, supported
}
func (m *Manager) Snapshot() *Status {
	model, supported := m.hardware()
	if model == "" {
		return nil
	}
	r := Status{Model: model, Status: "unknown"}

	if err := atomicfile.ReadJSON(m.StatePath, &r); err != nil && !errors.Is(err, os.ErrNotExist) {
		r.Status = "failed"
		r.Error = "état EEPROM illisible ; vérification requise"
	}
	r.Model = model
	if !supported {
		r.Status = "unsupported"
		r.Error = "modèle non pris en charge pour une préparation différée"
	}
	r.Stale = due(r.CheckedAt, m.Now()) || r.Package.Error != "" || due(r.Package.CheckedAt, m.Now())
	return &r
}

// Report omits the private configuration and guard ownership from web polling.
func (m *Manager) Report() *Status {
	r := m.Snapshot()
	if r == nil {
		return nil
	}
	r.ServiceGuard = false
	if r.Stale && r.Status == "current" {
		r.Status = "stale"
	}
	if r.Plan != nil {
		plan := *r.Plan
		plan.Config = nil
		r.Plan = &plan
	}
	return r
}
func (m *Manager) command(ctx context.Context, duration time.Duration, name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, duration)
	defer cancel()
	return m.Run(ctx, name, args...)
}
func (m *Manager) bootID() (string, error) {
	id := m.read("proc/sys/kernel/random/boot_id")
	if id == "" {
		return "", errors.New("identité du démarrage Linux inconnue")
	}
	return id, nil
}

// Defaults are sourced as shell by the official tool. Accept only literal
// assignments here; refusing a dynamic/custom configuration is safer than
// claiming we can override it with env (the defaults file has precedence).
var assignment = regexp.MustCompile(`^([A-Z][A-Z0-9_]*)=(?:"([a-zA-Z0-9_./:+ -]*)"|'([a-zA-Z0-9_./:+ -]*)'|([a-zA-Z0-9_./:+-]*))$`)

func (m *Manager) defaults() (map[string]string, error) {
	values := map[string]string{}
	for _, pair := range os.Environ() {
		key, value, ok := strings.Cut(pair, "=")
		if ok && (strings.HasPrefix(key, "RPI_EEPROM_") || strings.HasPrefix(key, "FIRMWARE_") || key == "EEPROM_CONFIG_HOOK" || key == "STRICT_MIN_VER_CHECK") {
			values[key] = value
		}
	}
	b, err := os.ReadFile(m.path("etc/default/rpi-eeprom-update"))
	if errors.Is(err, os.ErrNotExist) {
		return values, nil
	}
	if err != nil {
		return nil, err
	}
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		match := assignment.FindStringSubmatch(line)
		if match == nil {
			return nil, errors.New("configuration EEPROM dynamique non prise en charge ; vérifiez /etc/default/rpi-eeprom-update")
		}
		value := match[2] + match[3] + match[4]
		values[match[1]] = value
	}
	return values, nil
}
func protection(v map[string]string) string {
	if v["RPI_EEPROM_IMMEDIATE_UPDATE"] != "" && v["RPI_EEPROM_IMMEDIATE_UPDATE"] != "0" {
		return "flashage immédiat configuré sur l'hôte ; préparation différée indisponible"
	}
	if v["RPI_EEPROM_ALLOW_DOWNGRADE"] != "" && v["RPI_EEPROM_ALLOW_DOWNGRADE"] != "0" {
		return "downgrade autorisé sur l'hôte ; préparation Jeehost refusée"
	}
	if v["STRICT_MIN_VER_CHECK"] == "0" {
		return "contrôle matériel minimal désactivé sur l'hôte"
	}
	if v["EEPROM_CONFIG_HOOK"] != "" {
		return "hook personnalisé de configuration du bootloader"
	}
	// These alter hardware identity, firmware paths or the update mechanism.
	for _, key := range []string{"BOOTLOADER_UPDATE_IMAGE", "VL805_UPDATE_IMAGE", "OVERWRITE_CONFIG", "DT_BOOTLOADER_TS", "DT_MIN_BOOT_VER", "UPDATE_PENDING_FLAG", "FIRMWARE_ROOT", "FIRMWARE_IMAGE_DIR", "RECOVERY_BIN", "CM4_ENABLE_RPI_EEPROM_UPDATE", "AB_EEPROM"} {
		if v[key] != "" {
			return "configuration EEPROM personnalisée : " + key
		}
	}
	return ""
}
func bootPath(v map[string]string, m *Manager) (string, error) {
	p := v["BOOTFS"]
	if p == "" {
		if m.exists("boot/firmware/config.txt") {
			p = "/boot/firmware"
		} else {
			p = "/boot"
		}
	}
	if p != "/boot" && p != "/boot/firmware" {
		return "", errors.New("partition de démarrage personnalisée non prise en charge")
	}
	if !m.exists(strings.TrimPrefix(p, "/") + "/config.txt") {
		return "", errors.New("partition de démarrage Raspberry Pi indisponible")
	}
	return p, nil
}
func (m *Manager) pending(boot string) (bool, int64, error) {

	pending := m.exists("run/rpi-eeprom-update-pending")
	var target int64
	for _, name := range []string{"pieeprom.upd", "pieeprom.sig", "recovery.bin", "vl805.bin", "vl805.sig"} {
		pending = pending || m.exists(boot+"/"+name)
	}
	if m.exists(boot + "/pieeprom.upd") {
		f, err := os.Open(m.path(boot + "/pieeprom.upd"))
		if err != nil {
			return pending, 0, err
		}
		defer f.Close()
		// Firmware images are at most 2 MiB on supported boards. No subprocess or
		// interpretation of firmware bytes; only the official BUILD_TIMESTAMP marker.
		b := make([]byte, (2<<20)+1)
		n, err := io.ReadFull(f, b)
		if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
			return pending, 0, err
		}
		if n > 2<<20 {
			return pending, 0, errors.New("image EEPROM préparée trop volumineuse")
		}
		matches := regexp.MustCompile(`BUILD_TIMESTAMP=([0-9]{9,12})`).FindAllSubmatch(b[:n], -1)
		for _, match := range matches {
			v, _ := strconv.ParseInt(string(match[1]), 10, 64)
			if target != 0 && target != v {
				return pending, 0, errors.New("cible EEPROM préparée ambiguë")
			}
			target = v
		}
	}
	return pending, target, nil
}

type machineResult struct {
	USBCurrent string `json:"VL805_CURRENT"`
	USBLatest  string `json:"VL805_LATEST"`
	USBEeprom  bool   `json:"VL805_EEPROM"`
	Exit       string `json:"EXITCODE"`
	Current    int64  `json:"BOOTLOADER_CURRENT"`
	Latest     int64  `json:"BOOTLOADER_LATEST"`
}

func (r machineResult) usbTarget() string {
	if r.usbUpdate() {
		return r.USBLatest
	}
	return r.USBCurrent
}
func (r machineResult) usbUpdate() bool {
	if !r.USBEeprom {
		return false
	}
	current, err1 := strconv.ParseUint(r.USBCurrent, 16, 64)
	latest, err2 := strconv.ParseUint(r.USBLatest, 16, 64)
	return err1 == nil && err2 == nil && current > 0 && latest > current
}

func exitCode(err error) int {
	if err == nil {
		return 0
	}
	var e interface{ ExitCode() int }
	if errors.As(err, &e) {
		return e.ExitCode()
	}
	return -1
}

// -m suppresses interactive update prompts even on versions that offer them.
// -j requires -m; old packages support the same structured key/value fields.
func (m *Manager) versions(ctx context.Context) (machineResult, string, error) {
	var r machineResult
	help, err := m.command(ctx, 10*time.Second, "rpi-eeprom-update", "-h")
	if err != nil {
		return r, "", errors.New("aide rpi-eeprom-update indisponible")
	}
	h := string(help)
	if !strings.Contains(h, "-m ") {
		return r, "", errors.New("sortie structurée rpi-eeprom-update non prise en charge")
	}
	f, err := os.CreateTemp(filepath.Dir(m.StatePath), ".eeprom-status-*")
	if err != nil {
		return r, "", err
	}
	path := f.Name()
	f.Close()
	defer os.Remove(path)
	args := []string{"-m", path}
	jsonOutput := strings.Contains(h, "-j ")
	if jsonOutput {
		args = append(args, "-j")
	}
	out, runErr := m.command(ctx, 30*time.Second, "rpi-eeprom-update", args...)
	code := exitCode(runErr)
	if code != 0 && code != 1 && code != 3 {
		return r, "", fmt.Errorf("vérification rpi-eeprom-update en échec (code %d)", code)
	}
	resultFile, err := os.Open(path)
	if err != nil {
		return r, "", err
	}
	b, err := io.ReadAll(io.LimitReader(resultFile, 16385))
	resultFile.Close()
	if err != nil {
		return r, "", err
	}
	if len(b) > 16384 {
		return r, "", errors.New("statut EEPROM trop volumineux")
	}
	if jsonOutput {
		err = json.Unmarshal(b, &r)
	} else {
		for _, line := range strings.Split(string(b), "\n") {
			k, v, ok := strings.Cut(line, "=")
			if !ok {
				continue
			}
			v = strings.Trim(v, "\"'")
			switch k {
			case "EXITCODE":
				r.Exit = v
			case "BOOTLOADER_CURRENT":
				r.Current, _ = strconv.ParseInt(v, 10, 64)
			case "BOOTLOADER_LATEST":
				r.Latest, _ = strconv.ParseInt(v, 10, 64)
			case "VL805_CURRENT":
				r.USBCurrent = v
			case "VL805_LATEST":
				r.USBLatest = v
			case "VL805_EEPROM":
				r.USBEeprom = v == "yes" || v == "true"
			}
		}
	}
	if code == 3 {
		return r, string(out), errors.New("version EEPROM figée (FREEZE_VERSION)")
	}
	expected := "EXIT_SUCCESS"
	if code == 1 {
		expected = "EXIT_UPDATE_REQUIRED"
	}
	if err != nil || r.Exit != expected || r.Current <= 0 || r.Latest <= 0 {
		return r, string(out), errors.New("version EEPROM inconnue ou sortie structurée incohérente")
	}
	if r.Exit == "EXIT_UPDATE_REQUIRED" && r.Latest <= r.Current && !r.usbUpdate() {
		return r, string(out), errors.New("mise à jour EEPROM inconnue dans la sortie de l'outil")
	}
	return r, string(out), nil
}

func due(t, now time.Time) bool               { return t.IsZero() || now.Sub(t) >= 24*time.Hour || t.After(now) }
func (m *Manager) Work(apply bool) tasks.Work { return m.work(apply, true) }
func (m *Manager) work(apply, refresh bool) tasks.Work {
	return func(ctx context.Context, p *tasks.Progress) (result error) {
		ctx, cancel := context.WithTimeout(ctx, 25*time.Minute)
		defer cancel()
		if m.Blocked != nil && m.Blocked() {
			return errors.New("maintenance EEPROM bloquée par une autre opération système")
		}
		model, supported := m.hardware()
		if model == "" {
			return errors.New("machine non Raspberry Pi")
		}
		var saved Status
		if err := atomicfile.ReadJSON(m.StatePath, &saved); err != nil && !errors.Is(err, os.ErrNotExist) {
			return errors.New("état EEPROM illisible ; fichier conservé, intervention requise")
		}
		r := m.Snapshot()
		if r == nil {
			r = &Status{Model: model}
		}
		if err := m.recoverGuard(ctx, r); err != nil {
			return err
		}
		oldPlan := r.Plan
		var boot string
		r.Status = "failed"
		r.Error = ""
		r.Protection = ""
		r.RebootRequired = false
		r.CheckedAt = m.Now()
		defer func() {
			if result != nil {
				if boot != "" && r.Plan != nil {
					if pending, _, _ := m.pending(boot); pending {
						r.RebootRequired = true
					}
				}
				r.Error = result.Error()
				if r.Status != "unsupported" && r.Status != "tool_missing" && r.Status != "protected" && r.Status != "reboot_required" && r.Status != "unknown" {
					r.Status = "failed"
				}
			}
			result = errors.Join(result, atomicfile.WriteJSON(m.StatePath, r))
		}()
		if !supported {
			r.Status = "unsupported"
			return errors.New("modèle Raspberry Pi non pris en charge pour une préparation différée")
		}
		if !m.exists("run/systemd/system") {
			r.Status = "unsupported"
			return errors.New("systemd hôte requis")
		}
		if _, err := m.LookPath("rpi-eeprom-update"); err != nil {
			r.Status = "tool_missing"
			return errors.New("outil rpi-eeprom-update absent ; installez le paquet officiel rpi-eeprom")
		}
		if err := os.MkdirAll(filepath.Dir(m.StatePath), 0700); err != nil {
			return err
		}
		v, err := m.defaults()
		if err != nil {
			return err
		}
		r.Protection = protection(v)
		r.Channel = v["FIRMWARE_RELEASE_STATUS"]
		if r.Channel == "" {
			r.Channel = "default"
		}
		boot, err = bootPath(v, m)
		if err != nil {
			r.Status = "unsupported"
			return err
		}
		mount, err := m.command(ctx, 10*time.Second, "findmnt", "--noheadings", "--output", "TARGET,FSTYPE,OPTIONS", "--target", boot)
		if err != nil {
			return errors.New("partition de démarrage non vérifiable")
		}
		mountFields := strings.Fields(string(mount))
		if len(mountFields) != 3 || mountFields[0] != boot || mountFields[1] != "vfat" || !strings.Contains(","+mountFields[2]+",", ",rw,") {
			r.Status = "unsupported"
			return errors.New("partition de démarrage FAT montée en écriture requise pour une préparation différée")
		}
		bootID, err := m.bootID()
		if err != nil {
			return err
		}
		current, out, err := m.versions(ctx)
		if err != nil {
			if strings.Contains(err.Error(), "inconnue") {
				r.Status = "unknown"
			}
			if strings.Contains(err.Error(), "figée") {
				r.Status = "protected"
				r.Protection = err.Error()
			}
			return err
		}
		r.Current = current.Current
		r.Available = current.Latest
		r.USBCurrent = current.USBCurrent
		r.USBAvailable = current.USBLatest
		// Output is also authoritative for defaults supplied by the installed tool.
		for _, line := range strings.Split(out, "\n") {
			if strings.HasPrefix(strings.TrimSpace(line), "RELEASE:") {
				fields := strings.Fields(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "RELEASE:")))
				if len(fields) > 0 {
					r.Channel = fields[0]
				}
			}
		}
		pending, target, err := m.pending(boot)
		if err != nil {
			return err
		}
		if oldPlan != nil && oldPlan.BootID != bootID {
			if oldPlan.Target > 0 && r.Current == oldPlan.Target && (oldPlan.USBTarget == "" || r.USBCurrent == oldPlan.USBTarget) && !pending {
				r.Status = "verified"
				r.Plan = nil
			} else {
				r.Status = "failed"
				r.RebootRequired = pending
				return errors.New("après redémarrage, la version active ou les fichiers de préparation ne confirment pas la réussite EEPROM")
			}
		} else if pending {
			r.RebootRequired = true
			r.Status = "reboot_required"
			if oldPlan == nil {
				r.Plan = &Plan{BootID: bootID, Before: r.Current, Target: target, External: true}
			} else {
				r.Plan = oldPlan
			}
			if apply {
				return errors.New("mise à jour EEPROM déjà préparée ; redémarrage requis")
			}
		} else if oldPlan != nil {
			// An interrupted intent with no staged files may be explicitly retried.
			// Checking alone preserves the failure and never restarts preparation.
			r.Status = "failed"
			if !apply {
				return errors.New("préparation EEPROM interrompue ou annulée ; vérifiez puis réessayez explicitement")
			}
			r.Plan = nil
		}

		config, err := m.command(ctx, 15*time.Second, "rpi-eeprom-config")
		if err != nil {
			return errors.New("configuration active du bootloader illisible")
		}
		if len(strings.Split(strings.TrimSpace(string(config)), "\n")) < 3 {
			r.Protection = "configuration du bootloader incomplète ; copie sûre impossible"
		}
		if oldPlan != nil && oldPlan.BootID != bootID && r.Status == "verified" {
			if err = preservesConfig(oldPlan.Config, string(config)); err != nil {
				r.Status = "failed"
				r.Plan = oldPlan
				return err
			}
		}
		if regexp.MustCompile(`(?m)^FREEZE_VERSION=1\s*$`).Match(config) {
			r.Protection = "version EEPROM figée (FREEZE_VERSION=1)"
		}
		if reason := m.serviceProtection(ctx); reason != "" {
			r.Protection = reason
		}
		if r.Protection != "" {
			if !pending {
				r.Status = "protected"
			}
			if apply {
				return errors.New(r.Protection)
			}
		}
		// Index refresh failure must not erase the local firmware result or imply
		// absence of remote updates. Retry automatically only after 24 hours.
		maint := provision.Maintainer{Root: m.Root, Run: m.deferredRunner}
		pkg := r.Package
		var pkgErr error
		if refresh || due(r.PackageAttemptAt, m.Now()) {
			r.PackageAttemptAt = m.Now()
			pkg, pkgErr = maint.CheckEEPROM(ctx, p.Step)
			if pkgErr != nil {
				r.Package.Error = pkgErr.Error()
				r.Stale = true
			} else {
				r.Package = pkg
			}
		} else if pkg.Error != "" {
			pkgErr = errors.New(pkg.Error)
		}
		if pkgErr != nil && apply {
			return pkgErr
		}

		if pkg.Held {
			r.Protection = "paquet rpi-eeprom figé par APT"
			if !pending {
				r.Status = "protected"
			}
			if apply {
				return errors.New(r.Protection)
			}
		}
		if pending {
			return p.Step("Mise à jour EEPROM préparée ; redémarrage requis")
		}
		if r.Protection != "" {
			return nil
		}
		if r.Status != "verified" {
			r.Status = "current"
			if r.Available > r.Current || current.usbUpdate() || pkg.Available {
				r.Status = "available"
			}
			if pkgErr != nil && r.Status == "current" {
				r.Status = "unknown"
			}
		}
		if !apply {
			return nil
		}
		if r.Status != "available" {
			return errors.New("aucune mise à jour EEPROM vérifiée disponible")
		}

		cleanup, err := m.guardService(ctx, r)
		if cleanup != nil {
			defer func() { result = errors.Join(result, cleanup()) }()
		}
		if err != nil {
			r.Status = "protected"
			r.Protection = err.Error()
			return err
		}
		if pending, target, err = m.pending(boot); err != nil {
			return err
		} else if pending {
			r.Status = "reboot_required"
			r.RebootRequired = true
			r.Plan = &Plan{BootID: bootID, Before: r.Current, Target: target, External: true}
			return p.Step("Préparation EEPROM détectée depuis un outil système ; redémarrage requis")
		}
		r.Status = "preparing"
		r.Plan = &Plan{BootID: bootID, Before: r.Current, Target: r.Available, USBTarget: current.usbTarget(), Config: configValues(string(config))}
		if err = atomicfile.WriteJSON(m.StatePath, r); err != nil {
			return err
		}
		if pkg.Available {
			installed, err := maint.UpgradeEEPROM(ctx, p.Step)
			if err != nil {
				return err
			}
			r.Package.Installed = installed
			r.Package.Candidate = installed
			r.Package.Available = false
			// Package scripts may have staged an update; never apply it a second time.
			if pending, target, err = m.pending(boot); err != nil {
				return err
			}
			if !pending {
				current, _, err = m.versions(ctx)
				if err != nil {
					return err
				}
				r.Available = current.Latest
				r.USBCurrent = current.USBCurrent
				r.USBAvailable = current.USBLatest
			}
		}
		if !pending && r.Available <= r.Current && !current.usbUpdate() {
			r.Status = "current"
			r.Plan = nil
			return p.Step("Paquet actualisé ; aucune EEPROM plus récente sur le canal configuré")
		}
		// Revalidate host defaults after APT conffile handling as well.
		afterDefaults, err := m.defaults()
		if err != nil {
			return err
		}
		if reason := protection(afterDefaults); reason != "" {
			r.Protection = reason
			r.Status = "protected"
			return errors.New(reason)
		}
		if afterDefaults["FIRMWARE_RELEASE_STATUS"] != v["FIRMWARE_RELEASE_STATUS"] {
			return errors.New("canal EEPROM modifié pendant la préparation")
		}
		if !pending {
			r.Status = "preparing"
			r.Plan = &Plan{BootID: bootID, Before: r.Current, Target: r.Available, USBTarget: current.usbTarget(), Config: configValues(string(config))}
			if err = atomicfile.WriteJSON(m.StatePath, r); err != nil {
				return err
			}
			if err = p.Step("Préparation de l'EEPROM pour le prochain redémarrage ; configuration conservée"); err != nil {
				return err
			}
			_, err = m.command(ctx, 2*time.Minute, "env", "RPI_EEPROM_IMMEDIATE_UPDATE=0", "rpi-eeprom-update", "-a")
			if err != nil {
				return fmt.Errorf("préparation EEPROM en échec (code %d) ; vérifiez avant de réessayer", exitCode(err))
			}
			pending, target, err = m.pending(boot)
			if err != nil {
				return err
			}
		}
		if !pending {
			return errors.New("l'outil n'a pas confirmé de préparation EEPROM différée")
		}
		usbTarget := current.USBCurrent
		if current.usbUpdate() {
			usbTarget = current.USBLatest
		}
		if target == 0 && current.usbUpdate() {
			target = r.Current
		}
		r.Plan = &Plan{BootID: bootID, Before: r.Current, Target: target, USBTarget: usbTarget, Config: configValues(string(config))}
		if m.exists(boot + "/pieeprom.upd") {
			staged, err := m.command(ctx, 15*time.Second, "rpi-eeprom-config", boot+"/pieeprom.upd")
			if err != nil {
				return errors.New("configuration de l'EEPROM préparée illisible")
			}
			if err = preservesConfig(r.Plan.Config, string(staged)); err != nil {
				r.Status = "failed"
				r.RebootRequired = true
				return err
			}
		}
		r.Status = "reboot_required"
		r.RebootRequired = true
		if target == 0 {
			r.Error = "version de l'image préparée inconnue ; résultat à vérifier après reboot"
		}
		return p.Step("Redémarrage requis ; déclenchez-le depuis les commandes de la machine")
	}
}

// env affects both the explicit tool and its package maintainer scripts. The
// host defaults are checked first because they override environment variables.
func (m *Manager) deferredRunner(ctx context.Context, name string, args ...string) ([]byte, error) {
	return m.Run(ctx, "env", append([]string{"RPI_EEPROM_IMMEDIATE_UPDATE=0", name}, args...)...)
}

func (m *Manager) Tick(ctx context.Context, startup bool) error {
	_, err := m.startCheck(ctx, startup)
	return err
}
func (m *Manager) startCheck(ctx context.Context, startup bool) (bool, error) {
	r := m.Snapshot()
	if r == nil {
		return false, nil
	}
	if !startup && !due(r.CheckedAt, m.Now()) {
		return false, nil
	}
	task, err := m.Tasks.StartWhen(ctx, "eeprom-check", func() (bool, error) {
		if m.Blocked != nil && m.Blocked() {
			return false, nil
		}
		fresh := m.Snapshot()
		return fresh != nil && (startup || due(fresh.CheckedAt, m.Now())), nil
	}, m.work(false, false))
	return task.ID != "", err
}
func (m *Manager) RunChecks(ctx context.Context, onError func(error)) {
	startup := true
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		if started, err := m.startCheck(ctx, startup); err != nil {
			if onError != nil {
				onError(err)
			}
		} else if started {
			startup = false
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

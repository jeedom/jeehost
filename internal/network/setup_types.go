package network

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jeedom/jeehost/internal/atomicfile"
)

const nmUnit = "NetworkManager.service"
const nmConfig = "/etc/NetworkManager/conf.d/95-jeehost-networkmanager.conf"
const nmRuntimeMask = "/run/systemd/system/NetworkManager.service"
const setupGrace = 2 * time.Minute

var legacyUnits = []string{"networking.service", "ifup@.service", "systemd-networkd.service", "systemd-networkd.socket", "systemd-networkd-wait-online.service", "connman.service", "dhcpcd.service", "dhcpcd5.service", "dhcpcd@.service", "dhclient.service", "dhclient@.service", "wicd.service", "wmsgd.service", "iwd.service", "wpa_supplicant@.service", "wpa_supplicant-nl80211@.service", "wpa_supplicant-wired@.service"}

type SetupReport struct {
	Installed      bool     `json:"installed"`
	Active         bool     `json:"active"`
	Ready          bool     `json:"ready"`
	CanInstall     bool     `json:"can_install"`
	RebootRequired bool     `json:"reboot_required"`
	PendingReboot  bool     `json:"pending_reboot"`
	Phase          string   `json:"phase"`
	Reason         string   `json:"reason,omitempty"`
	Conflicts      []string `json:"conflicts"`
	Interfaces     []string `json:"interfaces"`
}
type unitState struct {
	Name    string `json:"name"`
	Load    string `json:"load"`
	Active  string `json:"active"`
	Enabled string `json:"enabled"`
}
type fileImage struct {
	Kind string `json:"kind"`
	Data []byte `json:"data,omitempty"`
	Link string `json:"link,omitempty"`
	Mode uint32 `json:"mode,omitempty"`
}
type setupFile struct {
	Path     string      `json:"path"`
	Before   fileImage   `json:"before"`
	After    fileImage   `json:"after"`
	Previous []fileImage `json:"previous,omitempty"`
}
type expectedLink struct {
	Name     string   `json:"name"`
	UUID     string   `json:"uuid"`
	Required bool     `json:"required"`
	Require4 bool     `json:"require4,omitempty"`
	Require6 bool     `json:"require6,omitempty"`
	IPv4     []string `json:"ipv4,omitempty"`
	IPv6     []string `json:"ipv6,omitempty"`
}
type setupState struct {
	Schema          int               `json:"schema"`
	ID              string            `json:"id"`
	BootID          string            `json:"boot_id"`
	Phase           string            `json:"phase"`
	Reboot          bool              `json:"reboot"`
	Started         bool              `json:"started,omitempty"`
	InstalledBefore bool              `json:"installed_before"`
	NM              unitState         `json:"nm"`
	Units           []unitState       `json:"units"`
	Sources         []sourceRevision  `json:"sources,omitempty"`
	Profiles        []importedProfile `json:"profiles,omitempty"`
	Expected        []expectedLink    `json:"expected,omitempty"`
	Files           []setupFile       `json:"files,omitempty"`
	Deadline        time.Time         `json:"deadline,omitempty"`
	RetryAfter      time.Time         `json:"retry_after,omitempty"`
	LastError       string            `json:"last_error,omitempty"`
	Resolver        fileImage         `json:"resolver"`
}

func (m *Manager) setupPath() string {
	return filepath.Join(filepath.Dir(m.Tasks.Dir), "network-setup.json")
}
func (m *Manager) saveSetup(s *setupState) error {
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	if len(b) >= 1<<20 {
		return errors.New("sauvegarde réseau trop volumineuse ; préparation suspendue")
	}
	return atomicfile.Write(m.setupPath(), append(b, '\n'), 0600)
}
func setupUnitAllowed(name string) bool {
	for _, u := range legacyUnits {
		if u == name {
			return true
		}
		prefix, _, template := strings.Cut(u, "@.")
		if template && strings.HasPrefix(name, prefix+"@") && strings.HasSuffix(name, ".service") && len(name) < 128 && !strings.ContainsAny(name, "/\\\n\r ") {
			return true
		}
	}
	return false
}
func setupPathAllowed(path, id string) bool {
	if path == nmConfig || path == nmRuntimeMask || path == "/etc/systemd/system/NetworkManager.service" || path == "/etc/systemd/system/multi-user.target.wants/NetworkManager.service" || path == "/etc/systemd/system/dbus-org.freedesktop.NetworkManager.service" {
		return true
	}
	if strings.HasPrefix(path, "/etc/systemd/system/") && filepath.Dir(path) == "/etc/systemd/system" {
		return setupUnitAllowed(filepath.Base(path))
	}
	return filepath.Dir(path) == "/etc/NetworkManager/system-connections" && strings.HasPrefix(filepath.Base(path), "jeehost-import-"+id+"-") && strings.HasSuffix(path, ".nmconnection")
}
func (m *Manager) loadSetup() (*setupState, error) {
	var s setupState
	err := atomicfile.ReadJSON(m.setupPath(), &s)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, errors.New("état de migration réseau illisible ; configuration conservée")
	}
	if s.Schema != 1 || !uuidPattern.MatchString(s.ID) || !uuidPattern.MatchString(s.BootID) || len(s.Files) > 128 || len(s.Profiles) > 32 || len(s.Sources) > 64 || len(s.Units) > 64 || len(s.Expected) > 32 || s.NM.Name != nmUnit {
		return nil, errors.New("état de migration réseau invalide")
	}
	switch s.Phase {
	case "preparing", "awaiting-reboot", "verifying", "complete", "rollback", "rolled-back":
	default:
		return nil, errors.New("phase de migration réseau invalide")
	}
	if !validImage(s.Resolver) {
		return nil, errors.New("sauvegarde DNS invalide")
	}
	for _, u := range s.Units {
		if !setupUnitAllowed(u.Name) {
			return nil, errors.New("service de migration réseau invalide")
		}
	}
	seen := map[string]bool{}
	for _, f := range s.Files {
		if !setupPathAllowed(f.Path, s.ID) || seen[f.Path] || len(f.Previous) > 4 {
			return nil, errors.New("chemin de migration réseau invalide")
		}
		seen[f.Path] = true
		for _, im := range append([]fileImage{f.Before, f.After}, f.Previous...) {
			if !validImage(im) {
				return nil, errors.New("sauvegarde réseau invalide")
			}
			if len(im.Data) > 64<<10 || len(im.Link) > 4096 {
				return nil, errors.New("sauvegarde réseau trop volumineuse")
			}
		}
	}
	for _, p := range s.Profiles {
		if !uuidPattern.MatchString(p.UUID) || validateImported(p) != nil {
			return nil, errors.New("profil importé invalide")
		}
	}
	for _, p := range s.Expected {
		if !interfacePattern.MatchString(p.Name) || (p.UUID != "" && !uuidPattern.MatchString(p.UUID)) {
			return nil, errors.New("interface attendue invalide")
		}
	}
	for _, r := range s.Sources {
		if filepath.Clean(r.Path) != r.Path || (!strings.HasPrefix(r.Path, "/etc/network/") && !strings.HasPrefix(r.Path, "/etc/systemd/network/") && !strings.HasPrefix(r.Path, "/run/systemd/network/") && !strings.HasPrefix(r.Path, "/usr/lib/systemd/network/")) {
			return nil, errors.New("source de migration réseau invalide")
		}
	}
	return &s, nil
}
func (m *Manager) SetupPending() bool {
	s, err := m.loadSetup()
	return err != nil || s != nil && s.Phase != "complete" && s.Phase != "rolled-back"
}

func (m *Manager) networkUnits(ctx context.Context) (map[string]unitState, error) {
	names := append([]string{nmUnit}, legacyUnits...)
	// Limit systemd's inventory to network managers. Enumerating every installed
	// unit is expensive on small boxes and consumes the shared inspection budget.
	// A template glob includes both its uninstantiated file and concrete instances.
	patterns := make([]string, len(names))
	for i, name := range names {
		patterns[i] = strings.Replace(name, "@.", "@*.", 1)
	}
	listing, err := m.Run(ctx, "systemctl", append([]string{"list-unit-files", "--full", "--no-pager", "--no-legend", "--type=service,socket"}, patterns...)...)
	if err != nil {
		return nil, fmt.Errorf("inventaire des gestionnaires réseau indisponible : %w", err)
	}
	result := map[string]unitState{}
	known := map[string]bool{}
	activeListing, err := m.Run(ctx, "systemctl", append([]string{"list-units", "--all", "--full", "--plain", "--no-pager", "--no-legend", "--type=service,socket"}, patterns...)...)
	if err != nil {
		return nil, fmt.Errorf("inventaire des gestionnaires réseau actifs indisponible : %w", err)
	}
	instances := map[string]bool{}
	for _, line := range strings.Split(listing+"\n"+activeListing, "\n") {
		f := strings.Fields(line)
		if len(f) >= 2 && setupUnitAllowed(f[0]) && strings.Contains(f[0], "@") && !strings.Contains(f[0], "@.") && !instances[f[0]] {
			instances[f[0]] = true
			names = append(names, f[0])
		}
	}
	if len(names) > 65 {
		return nil, errors.New("trop de gestionnaires réseau actifs")
	}
	for _, n := range names {
		result[n] = unitState{Name: n, Load: "not-found", Active: "inactive"}
		known[n] = true
	}
	// Unit files include templates (ifup@.service, wpa_supplicant@.service).
	// They cannot be queried with `show`: systemd requires an instance name.
	// Only list-units describes runtime state; installed, uninstantiated files
	// are inactive. Keep file enablement separate from the runtime LOAD column.
	for _, line := range strings.Split(listing, "\n") {
		f := strings.Fields(line)
		if len(f) < 2 || !known[f[0]] {
			continue
		}
		u := result[f[0]]
		u.Load, u.Enabled = "loaded", f[1]
		if strings.HasPrefix(u.Enabled, "masked") {
			u.Load = "masked"
		}
		result[f[0]] = u
	}
	for _, line := range strings.Split(activeListing, "\n") {
		f := strings.Fields(line)
		if len(f) < 4 || !known[f[0]] || strings.Contains(f[0], "@.") {
			continue
		}
		u := result[f[0]]
		u.Load, u.Active = f[1], f[2]
		result[f[0]] = u
	}
	// A running instance may only have its template in list-unit-files.
	// Read enablement for these concrete units so rollback can restore it.
	missing := []string{}
	for _, name := range names {
		u := result[name]
		if u.Load != "not-found" && u.Enabled == "" && !strings.Contains(name, "@.") {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		out, err := m.Run(ctx, "systemctl", append([]string{"show", "--no-pager", "--property=Id,Names,UnitFileState"}, missing...)...)
		if err != nil {
			return nil, fmt.Errorf("activation des instances réseau indisponible : %w", err)
		}
		id, aliases, enabled := "", "", ""
		flush := func() {
			for _, name := range append([]string{id}, strings.Fields(aliases)...) {
				u, ok := result[name]
				if ok && u.Enabled == "" {
					u.Enabled = enabled
					result[name] = u
				}
			}
			id, aliases, enabled = "", "", ""
		}
		for _, line := range strings.Split(out, "\n") {
			if strings.TrimSpace(line) == "" {
				flush()
				continue
			}
			k, v, _ := strings.Cut(line, "=")
			switch k {
			case "Id":
				id = v
			case "Names":
				aliases = v
			case "UnitFileState":
				enabled = v
			}
		}
		flush()
		for _, name := range missing {
			if result[name].Enabled == "" {
				return nil, errors.New("activation d’une instance réseau indéterminée : " + name)
			}
		}
	}
	return result, nil
}
func validImage(im fileImage) bool {
	return (im.Kind == "absent" || im.Kind == "file" || im.Kind == "link") && len(im.Data) <= 64<<10 && len(im.Link) <= 4096 && im.Mode & ^uint32(0777) == 0
}
func unitRunning(u unitState) bool {
	return u.Load != "not-found" && u.Active != "inactive" && u.Active != "failed"
}
func (m *Manager) RequireSetup(ctx context.Context) error {
	r := m.SetupStatus(ctx)
	if !r.Ready {
		return errors.New("terminez la préparation de NetworkManager dans Réseau : " + r.Reason)
	}
	return nil
}

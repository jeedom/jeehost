package network

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/jeedom/jeehost/internal/atomicfile"
	"github.com/jeedom/jeehost/internal/lock"
	"github.com/jeedom/jeehost/internal/tasks"
)

const hotspotRadioConfig = "/etc/NetworkManager/conf.d/96-jeehost-hotspot-radio.conf"

// An idle virtual interface can still scan and change its MAC address. Some
// embedded drivers then disturb an AP on the same physical radio. A persistent
// device policy prevents that even before Jeehost starts after a reboot.
type hotspotRadioDevice struct {
	Name    string `json:"name"`
	Managed bool   `json:"managed"`
}
type hotspotRadioState struct {
	ID        string               `json:"id"`
	Interface string               `json:"interface"`
	Radio     string               `json:"radio"`
	Devices   []hotspotRadioDevice `json:"devices"`
}
type hotspotRadioChange struct {
	Before *hotspotRadioState `json:"before,omitempty"`
	After  *hotspotRadioState `json:"after,omitempty"`
}

func (s *hotspotRadioState) validate() error {
	if s == nil {
		return nil
	}
	if !uuidPattern.MatchString(s.ID) || !interfacePattern.MatchString(s.Interface) ||
		!strings.HasPrefix(s.Radio, "/sys/devices/") || filepath.Clean(s.Radio) != s.Radio ||
		len(s.Devices) == 0 || len(s.Devices) > 32 {
		return errors.New("sauvegarde de radio hotspot invalide")
	}
	seen := map[string]bool{s.Interface: true}
	for _, d := range s.Devices {
		if !interfacePattern.MatchString(d.Name) || seen[d.Name] {
			return errors.New("interface de radio hotspot invalide")
		}
		seen[d.Name] = true
	}
	return nil
}
func (c *hotspotRadioChange) validate() error {
	return errors.Join(c.Before.validate(), c.After.validate())
}
func (m *Manager) hotspotRadioPath() string {
	return filepath.Join(filepath.Dir(m.Tasks.Dir), "network-hotspot-radio.json")
}
func (m *Manager) loadHotspotRadio() (*hotspotRadioState, error) {
	var s hotspotRadioState
	if err := atomicfile.ReadJSON(m.hotspotRadioPath(), &s); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, errors.New("lecture de la sauvegarde de radio hotspot impossible")
	}
	return &s, s.validate()
}
func (m *Manager) physicalRadio(name string) string {
	if !interfacePattern.MatchString(name) {
		return ""
	}
	resolved, err := filepath.EvalSymlinks(m.path("/sys/class/net/" + name + "/phy80211"))
	if err != nil {
		return ""
	}
	rel, err := filepath.Rel(m.path("/sys/devices"), resolved)
	if err != nil || rel == ".." || strings.HasPrefix(rel, "../") {
		return ""
	}
	return "/sys/devices/" + rel
}
func (m *Manager) radioDeviceState(ctx context.Context, name string) (int, error) {
	v, err := m.nmProperties(ctx, "GENERAL.STATE", "device", "show", name)
	fields := strings.Fields(v["GENERAL.STATE"])
	if err != nil || len(fields) == 0 {
		return 0, errors.New("lecture de l’interface de radio partagée impossible")
	}
	state, err := strconv.Atoi(fields[0])
	if err != nil || state < 10 || state > 120 {
		return 0, errors.New("état de l’interface de radio partagée invalide")
	}
	return state, nil
}
func radioConfig(s *hotspotRadioState) fileImage {
	if s == nil {
		return fileImage{Kind: "absent"}
	}
	var b strings.Builder
	b.WriteString("# Managed by Jeehost: keep sibling interfaces quiet while the hotspot is enabled.\n")
	for _, d := range s.Devices {
		fmt.Fprintf(&b, "\n[device-jeehost-hotspot-%s]\nmatch-device=interface-name:%s\nmanaged=0\n", d.Name, d.Name)
	}
	return fileImage{Kind: "file", Data: []byte(b.String()), Mode: 0600}
}
func (m *Manager) checkRadioConfig(states ...*hotspotRadioState) (fileImage, error) {
	current, err := m.fileImage(hotspotRadioConfig)
	if err != nil {
		return fileImage{}, err
	}
	for _, s := range states {
		if sameImage(current, radioConfig(s)) {
			return current, nil
		}
	}
	return fileImage{}, errors.New("configuration de radio hotspot modifiée hors de Jeehost ; fichier conservé")
}

// Preparing is read-only. Work persists this complete undo before touching NM.
func (m *Manager) prepareHotspotRadio(ctx context.Context, device, id string) (*hotspotRadioChange, error) {
	before, err := m.loadHotspotRadio()
	if err != nil {
		return nil, err
	}
	if _, err = m.checkRadioConfig(before, nil); err != nil {
		return nil, err
	}
	c := &hotspotRadioChange{Before: before}
	if device != "" {
		radio := m.physicalRadio(device)
		if radio == "" && before != nil {
			return nil, errors.New("radio du hotspot indisponible ; configuration conservée")
		}
		if radio != "" {
			after := &hotspotRadioState{ID: id, Interface: device, Radio: radio}
			entries, err := os.ReadDir(m.path("/sys/class/net"))
			if err != nil {
				return nil, err
			}
			for _, entry := range entries {
				name := entry.Name()
				if name == device || !m.supportedInterface(name) || !m.wireless(name) || m.physicalRadio(name) != radio {
					continue
				}
				state, err := m.radioDeviceState(ctx, name)
				if err != nil {
					return nil, err
				}
				if state >= 40 && state <= 110 {
					return nil, fmt.Errorf("%s utilise la radio du hotspot ; désactivez cette connexion avant de continuer", name)
				}
				d := hotspotRadioDevice{Name: name, Managed: state != 10}
				if before != nil && before.Radio == radio {
					for _, old := range before.Devices {
						if old.Name == name {
							d.Managed = old.Managed
						}
					}
				}
				after.Devices = append(after.Devices, d)
			}
			if len(after.Devices) != 0 {
				c.After = after
			}
		}
	}
	if before == nil && c.After == nil {
		return nil, nil
	}
	return c, c.validate()
}

func (m *Manager) changeHotspotRadio(ctx context.Context, c *hotspotRadioChange, undo bool) error {
	if c == nil {
		return nil
	}
	if err := c.validate(); err != nil {
		return err
	}
	previous, desired := c.Before, c.After
	if undo {
		previous, desired = desired, previous
	}
	current, err := m.checkRadioConfig(previous, desired, nil)
	if err != nil {
		return err
	}
	// A background repair also records the original management flags before any
	// mutation. Partial writes remain recoverable by the next monitor pass.
	if desired != nil {
		if m.physicalRadio(desired.Interface) != desired.Radio {
			return errors.New("radio du hotspot modifiée ; opération suspendue")
		}
		for _, d := range desired.Devices {
			if m.physicalRadio(d.Name) != desired.Radio {
				return errors.New("interface de radio partagée modifiée ; opération suspendue")
			}
			state, err := m.radioDeviceState(ctx, d.Name)
			if err != nil {
				return err
			}
			if state >= 40 && state <= 110 {
				return errors.New("une connexion utilise désormais la radio du hotspot")
			}
		}
		if err := atomicfile.WriteJSON(m.hotspotRadioPath(), desired); err != nil {
			return err
		}
	}
	want := radioConfig(desired)
	if !sameImage(current, want) {
		if err := m.writeImage(hotspotRadioConfig, want); err != nil {
			return err
		}
	}
	// Reload configuration, never restart NM or its unrelated connections. Do
	// this on retries too: a crash may have happened just before the reload.
	if _, err := m.nm(ctx, "general", "reload", "conf"); err != nil {
		return err
	}
	quiet := map[string]bool{}
	if desired != nil {
		for _, d := range desired.Devices {
			quiet[d.Name] = true
			if _, err := m.nm(ctx, "device", "set", d.Name, "managed", "no"); err != nil {
				return err
			}
		}
	}
	if previous != nil {
		for _, d := range previous.Devices {
			// Never re-enable a replacement device or an interface Jeehost found
			// unmanaged before the hotspot. Preserve that original choice.
			if quiet[d.Name] || m.physicalRadio(d.Name) != previous.Radio {
				continue
			}
			managed := "no"
			if d.Managed {
				managed = "yes"
			}
			if _, err := m.nm(ctx, "device", "set", d.Name, "managed", managed); err != nil {
				return err
			}
		}
	}
	if desired == nil {
		if err := os.Remove(m.hotspotRadioPath()); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		dir, err := os.Open(filepath.Dir(m.hotspotRadioPath()))
		if err != nil {
			return err
		}
		defer dir.Close()
		return dir.Sync()
	}
	return nil
}

func (m *Manager) hotspotRadioReady(ctx context.Context, c *hotspotRadioChange) bool {
	if c == nil {
		return true
	}
	if !reflect.DeepEqual(c.Before, c.After) {
		return false
	}
	if _, err := m.checkRadioConfig(c.After); err != nil {
		return false
	}
	for _, d := range c.After.Devices {
		state, err := m.radioDeviceState(ctx, d.Name)
		if err != nil || state != 10 {
			return false
		}
	}
	return true
}

// Adopt existing hotspots after upgrade, reapply runtime flags after NM restarts
// and restore siblings if the hotspot was disabled outside Jeehost. No healthy
// configuration creates a task or reloads NetworkManager on every observation.
func (m *Manager) ReconcileHotspotRadio(ctx context.Context) {
	m.reconcileHotspotRadio(ctx, m.wifiProfiles)
}

func (m *Manager) reconcileHotspotRadio(ctx context.Context, wifiProfiles profileReader) {
	if ctx.Err() != nil || m.Blocked != nil && m.Blocked() {
		return
	}
	// Sans interface Wi-Fi ni état de radio enregistré, aucun plan n'est
	// possible : ne pas relancer l'inventaire NetworkManager à chaque cycle.
	// Un état enregistré garde le contrôle complet (matériel retiré).
	if wireless, err := m.hasWirelessInterface(); err == nil && !wireless {
		if before, err := m.loadHotspotRadio(); err == nil && before == nil {
			if _, err := m.checkRadioConfig(nil); err == nil {
				m.setNetworkDiagnostic("radio", nil)
				return
			}
		}
	}
	serviceCtx := ctx
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	plan := func(ctx context.Context) (*hotspotRadioChange, error) {
		profiles, err := wifiProfiles(ctx)
		if err != nil {
			return nil, err
		}
		var device, id string
		for _, p := range profiles {
			if p.Mode != "ap" || !p.Owned || !p.Auto && p.Device == "" {
				continue
			}
			if id != "" {
				return nil, errors.New("plusieurs hotspots actifs ; contrôle de radio suspendu")
			}
			device, id = p.Interface, p.UUID
			if p.Device != "" {
				device = p.Device
			}
		}
		return m.prepareHotspotRadio(ctx, device, id)
	}
	c, err := plan(ctx)
	if err != nil {
		m.setNetworkDiagnostic("radio", err)
		return
	}
	if m.hotspotRadioReady(ctx, c) {
		m.setNetworkDiagnostic("radio", nil)
		return
	}
	_, err = m.Tasks.StartWhen(serviceCtx, "network-hotspot-radio", func() (bool, error) { return m.Blocked == nil || !m.Blocked(), nil }, func(ctx context.Context, p *tasks.Progress) (result error) {
		defer func() { m.setNetworkDiagnostic("radio", result) }()
		if m.BeforeChange != nil {
			if err := m.BeforeChange(ctx); err != nil {
				return err
			}
		}
		c, err := plan(ctx)
		if err != nil {
			return err
		}
		if err := m.changeHotspotRadio(ctx, c, false); err != nil {
			return err
		}
		return p.Step("Gestion des interfaces de la radio du hotspot rétablie")
	})
	if err != nil && !errors.Is(err, lock.ErrBusy) {
		m.setNetworkDiagnostic("radio", err)
	}
}

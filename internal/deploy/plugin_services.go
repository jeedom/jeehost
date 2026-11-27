package deploy

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"

	"github.com/jeedom/jeego/internal/atomicfile"
	"github.com/jeedom/jeego/internal/docker"
	"github.com/jeedom/jeego/internal/lock"
)

var ErrServiceDefinitionConflict = errors.New("identifiant de service déjà attribué")
var pluginID = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,63}$`)
var pluginMountPath = regexp.MustCompile(`^[a-zA-Z0-9_-]+(?:/[a-zA-Z0-9_-]+)*$`)
var unprivilegedUser = regexp.MustCompile(`^[1-9][0-9]{0,8}:[1-9][0-9]{0,8}$`)

func (d ServiceManifest) pluginMount(mount ServiceMount) bool {
	path, ok := strings.CutPrefix(mount.Source, "jeedom:plugins/"+d.Plugin+"/")
	return ok && pluginMountPath.MatchString(path) &&
		(path == "data" || strings.HasPrefix(path, "data/") ||
			mount.ReadOnly && (path == "core/config" || strings.HasPrefix(path, "core/config/")))
}

func (d ServiceManifest) validatePlugin() error {
	if !pluginID.MatchString(d.Plugin) ||
		d.ID == "mosquitto" && (d.Plugin != "mqtt2" || d.Integration != "mqtt2") ||
		d.JeedomConfig != "" && !strings.HasPrefix(d.JeedomConfig, "plugins/"+d.Plugin+"/data/") {
		return errors.New("identité du service de plugin invalide")
	}
	for _, c := range d.Containers {
		if len(c.Capabilities) != 0 || slices.ContainsFunc(c.Devices, func(device docker.DeviceMapping) bool {
			return !isSerialDeviceTemplate(device)
		}) {
			return errors.New("droits ou périphérique non autorisés pour un service de plugin")
		}
		for _, mount := range c.Mounts {
			if mount.Type == "bind" && !d.pluginMount(mount) &&
				!(mount.Source == "/run/dbus" && mount.Target == "/run/dbus" && mount.ReadOnly && unprivilegedUser.MatchString(c.User)) {
				return errors.New("montage non autorisé pour un service de plugin")
			}
		}
	}
	if d.Integration == "mqtt2" {
		c := d.Containers[0]
		// MQTT2 keeps the existing broker identity and named volume on disk.
		if c.ID != "broker" || Repository(c.Image) != Repository(legacyMosquittoImage) ||
			!slices.ContainsFunc(c.Mounts, func(m ServiceMount) bool {
				return m.Type == "volume" && m.Source == "data" && m.Target == "/mosquitto/data"
			}) {
			return errors.New("identité ou stockage du broker MQTT2 incompatible")
		}
	}
	return nil
}

func (m *Manager) pluginServiceDir() string {
	return filepath.Join(filepath.Dir(m.StatePath), "plugin-services")
}

func (m *Manager) loadPluginService(id string) (ServiceManifest, error) {
	var d ServiceManifest
	err := atomicfile.ReadJSON(filepath.Join(m.pluginServiceDir(), id+".json"), &d)
	if err != nil {
		return d, err
	}
	if d.ID != id || d.Plugin == "" {
		return d, errors.New("description de service de plugin invalide")
	}
	return d, d.Validate()
}

func (m *Manager) RegisterPluginService(plugin, id string, data []byte) error {
	d, err := parseService(data)
	if err != nil {
		return err
	}
	if d.ID != id || d.Plugin != "" || !pluginID.MatchString(plugin) {
		return errors.New("identité du service de plugin invalide")
	}
	d.Plugin = plugin
	if err = d.Validate(); err != nil {
		return err
	}

	// An already registered file can be reused while another task is running.
	current, err := m.loadPluginService(id)
	if err == nil && reflect.DeepEqual(current, d) {
		return nil
	}
	operation, err := lock.Acquire(m.Tasks.LockPath)
	if err != nil {
		return err
	}
	defer operation.Close()

	definitions, err := loadServiceManifests(m.ServiceCatalogPath)
	if err != nil {
		return err
	}
	if slices.ContainsFunc(definitions, func(existing ServiceManifest) bool { return existing.ID == id }) {
		return ErrServiceDefinitionConflict
	}
	current, err = m.loadPluginService(id)
	if err == nil {
		if current.Plugin != plugin || !sameServiceMembers(current, d) {
			return ErrServiceDefinitionConflict
		}
		if reflect.DeepEqual(current, d) {
			return nil
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	} else {
		entries, err := os.ReadDir(m.pluginServiceDir())
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if len(entries) >= 64 {
			return errors.New("catalogue limité à 64 services de plugins")
		}
	}
	if id == "mosquitto" {
		state, err := m.loadMosquitto()
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if state.Replacement != nil && current.Plugin != "" {
			return errors.New("remplacement de service en attente")
		}
	} else if state, err := m.loadServiceState(id); err == nil {
		installed := state.Current.Definition
		if (installed.Plugin != "" && installed.Plugin != plugin) || !sameServiceMembers(installed, d) ||
			current.Plugin == "" && (installed.JeedomConfig != d.JeedomConfig || !sameServiceRepositories(installed, d)) {
			return ErrServiceDefinitionConflict
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return atomicfile.WriteJSON(filepath.Join(m.pluginServiceDir(), id+".json"), d)
}

// Member identities are used in Docker resource names and saved plans.
func sameServiceMembers(a, b ServiceManifest) bool {
	if len(a.Containers) != len(b.Containers) {
		return false
	}
	for i, c := range a.Containers {
		other := b.Containers[i]
		if c.ID != other.ID {
			return false
		}
	}
	return true
}

func sameServiceRepositories(a, b ServiceManifest) bool {
	for i, c := range a.Containers {
		if Repository(c.Image) != Repository(b.Containers[i].Image) {
			return false
		}
	}
	return true
}

func (m *Manager) pluginServiceManifests() ([]ServiceManifest, error) {
	entries, err := os.ReadDir(m.pluginServiceDir())
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var result []ServiceManifest
	var invalid error
	for _, entry := range entries {
		id, ok := strings.CutSuffix(entry.Name(), ".json")
		if !ok || !serviceKey.MatchString(id) {
			continue
		}
		d, err := m.loadPluginService(id)
		if err != nil {
			invalid = errors.Join(invalid, fmt.Errorf("service de plugin %s : %w", id, err))
			continue
		}
		result = append(result, d)
	}
	return result, invalid
}

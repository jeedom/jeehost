package deploy

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"github.com/jeedom/jeehost/internal/docker"
)

const serialDeviceParameter = "serial-device"

var jeedomServiceConfig = regexp.MustCompile(`^plugins/[a-z][a-z0-9_-]*/data/(?:[a-zA-Z0-9_-]+/)*[a-zA-Z0-9_-]+\.(yaml|yml|json|conf)$`)
var serialTarget = regexp.MustCompile(`^/dev/[a-zA-Z][a-zA-Z0-9_-]{0,63}$`)
var serialTTY = regexp.MustCompile(`^/dev/(tty(USB|ACM|S|AMA|AML|mxc)[0-9]+|ttyLuna-Zigbee|S2)$`)
var serialLink = regexp.MustCompile(`^/dev/serial/by-(id|path)/[A-Za-z0-9_.:+-]+$`)

func isSerialDeviceTemplate(device docker.DeviceMapping) bool {
	return device.PathOnHost == "{{serial-device}}" && device.CgroupPermissions == "rw" &&
		serialTarget.MatchString(device.PathInContainer)
}

func (d ServiceManifest) hasSerialDevice() bool {
	return slices.ContainsFunc(d.Containers, func(c ServiceContainer) bool {
		return slices.ContainsFunc(c.Devices, isSerialDeviceTemplate)
	})
}

func (d ServiceManifest) usesJeedomStorage() bool {
	return slices.ContainsFunc(d.Containers, func(c ServiceContainer) bool {
		return slices.ContainsFunc(c.Mounts, func(m ServiceMount) bool {
			return m.Type == "bind" && strings.HasPrefix(m.Source, "jeedom:")
		})
	})
}

func validateServiceBindMount(root, source string) error {
	if relative, ok := strings.CutPrefix(source, "jeedom:"); ok {
		source = filepath.Join(root, relative)
		info, err := os.Stat(source)
		if err != nil || !info.IsDir() {
			return errors.New("dossier de données du service inaccessible")
		}
	}
	actual, err := filepath.EvalSymlinks(source)
	if err != nil || actual != source {
		return errors.New("montage hôte absent ou lien symbolique : " + source)
	}
	return nil
}

func validSerialDevicePath(path string) bool {
	return filepath.Clean(path) == path && (serialTTY.MatchString(path) || serialLink.MatchString(path))
}

func (p ServicePlan) validateHostResources() error {
	if p.Definition.usesJeedomStorage() {
		if !filepath.IsAbs(p.JeedomRoot) || filepath.Clean(p.JeedomRoot) != p.JeedomRoot || p.JeedomRoot == "/" {
			return errors.New("stockage du service invalide")
		}
	} else if p.JeedomRoot != "" {
		return errors.New("stockage Jeedom inattendu")
	}
	if !p.Definition.hasSerialDevice() || p.Parameters[serialDeviceParameter] == "" {
		if p.DeviceGroup != "" {
			return errors.New("groupe de périphérique inattendu")
		}
		return nil
	}
	group, err := strconv.ParseUint(p.DeviceGroup, 10, 32)
	if err != nil || strconv.FormatUint(group, 10) != p.DeviceGroup {
		return errors.New("groupe du périphérique série invalide")
	}
	return nil
}

func serialDeviceGroup(path string) (string, error) {
	if !validSerialDevicePath(path) {
		return "", errors.New("chemin du périphérique série invalide")
	}
	device, err := filepath.EvalSymlinks(path)
	if err != nil || !serialTTY.MatchString(device) {
		return "", errors.New("périphérique série absent ou non reconnu")
	}
	info, err := os.Stat(device)
	if err != nil || info.Mode()&os.ModeCharDevice == 0 {
		return "", errors.New("le périphérique doit être un port série")
	}
	return strconv.FormatUint(uint64(info.Sys().(*syscall.Stat_t).Gid), 10), nil
}

func checkServiceConfig(root, path string) error {
	config := filepath.Join(root, path)
	resolved, err := filepath.EvalSymlinks(config)
	if err != nil || resolved != config {
		return errors.New("préparez la configuration du service dans le plugin Jeedom")
	}
	info, err := os.Stat(config)
	if err != nil || !info.Mode().IsRegular() {
		return errors.New("configuration du service invalide")
	}
	return nil
}

func jeedomHTMLRoot(ctx context.Context, e Engine, s State) (string, error) {
	if s.Phase != "ready" || s.Reset != nil || s.ImageChange != nil || s.HostChange != nil {
		return "", errors.New("terminez d’abord l’installation ou la maintenance Jeedom")
	}
	v, err := e.Volume(ctx, s.Resources.HTML)
	if err != nil {
		return "", err
	}
	if err = s.validateVolume(v, s.Resources.HTML); err != nil {
		return "", err
	}
	if !filepath.IsAbs(v.Mountpoint) || filepath.Clean(v.Mountpoint) == "/" {
		return "", errors.New("stockage Jeedom inaccessible")
	}
	return filepath.Clean(v.Mountpoint), nil
}

func (m *Manager) prepareServiceHostResources(ctx context.Context, e Engine, plan *ServicePlan, previous *ServicePlan) error {
	if plan.Definition.usesJeedomStorage() {
		state, err := LoadState(m.StatePath)
		if err != nil {
			return err
		}
		root, err := jeedomHTMLRoot(ctx, e, state)
		if err != nil {
			return err
		}
		if previous == nil && plan.Definition.JeedomConfig != "" {
			if err := checkServiceConfig(root, plan.Definition.JeedomConfig); err != nil {
				return err
			}
		} else if previous != nil && root != previous.JeedomRoot {
			return errors.New("stockage Jeedom modifié ; reconfigurez le service")
		}
		plan.JeedomRoot = root
	}
	if device := plan.Parameters[serialDeviceParameter]; plan.Definition.hasSerialDevice() && device != "" {
		if previous != nil && device == previous.Parameters[serialDeviceParameter] {
			plan.DeviceGroup = previous.DeviceGroup
			return nil
		}
		group, err := serialDeviceGroup(device)
		if err != nil {
			return err
		}
		plan.DeviceGroup = group
	}
	return nil
}

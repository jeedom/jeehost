package deploy

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeedom/jeehost/internal/docker"
)

func TestRadioServicesUseJeedomStorage(t *testing.T) {
	for _, tc := range []struct {
		id, plugin, version, image, target, config string
		mounts                                     int
	}{
		{"zigbee2mqtt", "z2m", "2.9.1", "ghcr.io/koenkk/zigbee2mqtt:2.9.1", "/app/data", "serial: {port: tcp://coordinator:6638}\n", 1},
		{"zwave-js-ui", "zwavejs", "11.23.0", "ghcr.io/zwave-js/zwave-js-ui:11.23.0", "/usr/src/app/store", `{"zwave":{"port":"tcp://coordinator:6638"}}`, 2},
	} {
		t.Run(tc.id, func(t *testing.T) {
			m, e, _ := catalogFixture(t)
			registerServiceFixture(t, m, tc.plugin, tc.id)
			state := State{
				SchemaVersion: 1, ID: strings.Repeat("a", 32), Settings: DefaultSettings(),
				Phase: "ready", PinnedImage: Repository(DefaultImage) + "@" + testDigest,
				ImageID: testImageID, ContainerID: strings.Repeat("c", 64), Mode: "manual", Desired: "stopped",
			}
			if err := SaveState(m.StatePath, state); err != nil {
				t.Fatal(err)
			}
			root := t.TempDir()
			e.volumes[HTMLVolume] = docker.Volume{Name: HTMLVolume, Driver: "local", Labels: labels(state.ID, "html"), Mountpoint: root}

			var d ServiceManifest
			for _, service := range m.Services() {
				if service.ID == tc.id {
					d = *service.Definition
				}
			}
			if d.ID == "" {
				t.Fatal("service missing from the catalog")
			}
			request := ServiceRequest{Version: tc.version, Parameters: map[string]string{serialDeviceParameter: ""}}
			if err := runCatalog(m, d, "install", request); err == nil || e.pulls != 0 {
				t.Fatalf("install without a prepared configuration should fail before pulling: %v", err)
			}
			if tc.id == "zwave-js-ui" {
				if err := os.MkdirAll(filepath.Join(root, "plugins/zwavejs/core/config/config"), 0755); err != nil {
					t.Fatal(err)
				}
			}
			config := filepath.Join(root, d.JeedomConfig)
			if err := os.MkdirAll(filepath.Dir(config), 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink("/dev/null", config); err != nil {
				t.Fatal(err)
			}
			if err := runCatalog(m, d, "install", request); err == nil || e.pulls != 0 {
				t.Fatalf("symlink configuration should be refused before pulling: %v", err)
			}
			if err := os.Remove(config); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(config, []byte(tc.config), 0640); err != nil {
				t.Fatal(err)
			}
			db := filepath.Join(filepath.Dir(config), "database.db")
			if err := os.WriteFile(db, []byte("paired-device"), 0640); err != nil {
				t.Fatal(err)
			}
			if err := runCatalog(m, d, "install", request); err != nil {
				t.Fatal(err)
			}
			s, err := m.loadServiceState(d.ID)
			if err != nil {
				t.Fatal(err)
			}
			status := m.ServiceStatus(context.Background(), d)
			if len(status.JeedomPaths) == 0 || len(status.Volumes) > 0 || !strings.HasPrefix(status.JeedomPaths[0], "plugins/"+tc.plugin+"/") {
				t.Fatal(status)
			}
			spec := serviceMemberSpec(s, s.Current, 0)
			if s.Current.Members[0].Reference != tc.image ||
				spec.User != "33:33" || spec.HostConfig.NetworkMode != "host" ||
				len(spec.HostConfig.Devices) != 0 || len(spec.HostConfig.Mounts) != tc.mounts {
				t.Fatalf("unexpected service plan or Docker spec: %+v, %+v", s.Current, spec)
			}
			mount := spec.HostConfig.Mounts[0]
			if mount.Source != filepath.Dir(config) || mount.Target != tc.target || mount.ReadOnly {
				t.Fatalf("unexpected data mount: %+v", mount)
			}
			if tc.id == "zwave-js-ui" {
				definitions := spec.HostConfig.Mounts[1]
				if definitions.Source != filepath.Join(root, "plugins/zwavejs/core/config/config") || definitions.Target != "/jeedom-device-config" || !definitions.ReadOnly {
					t.Fatalf("unexpected device definitions mount: %+v", definitions)
				}
			}
			settings := config + ".local"
			if err := os.Rename(config, settings); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(filepath.Base(settings), config); err != nil {
				t.Fatal(err)
			}
			e.next = true
			if err := runCatalog(m, d, "update", ServiceRequest{Confirm: true}); err != nil {
				t.Fatalf("update with a symlinked configuration: %v", err)
			}
			if err := os.Remove(config); err != nil {
				t.Fatal(err)
			}
			if err := runCatalog(m, d, "update", ServiceRequest{Confirm: true}); err != nil {
				t.Fatalf("update without inspecting the plugin configuration: %v", err)
			}
			if err := os.Rename(settings, config); err != nil {
				t.Fatal(err)
			}
			for _, action := range []string{"stop", "start", "remove"} {
				if err := runCatalog(m, d, action, ServiceRequest{Confirm: true}); err != nil {
					t.Fatalf("%s: %v", action, err)
				}
			}
			if got, err := os.ReadFile(db); err != nil || string(got) != "paired-device" {
				t.Fatalf("device database changed: %q, %v", got, err)
			}
			if status := m.ServiceStatus(context.Background(), d); !status.Removed {
				t.Fatalf("service was not removed: %+v", status)
			}
		})
	}
}

func TestServiceSerialMappingNeedsAnAllowedDevice(t *testing.T) {
	for _, path := range []string{"/dev/sda", "/dev/null", "/etc/passwd", "/dev/serial/by-id/../ttyUSB0", "/dev/ttyUSB0/"} {
		if validSerialDevicePath(path) {
			t.Fatalf("accepted invalid device path %q", path)
		}
	}
	devices := []string{"/dev/ttyUSB0", "/dev/ttyACM1", "/dev/ttyLuna-Zigbee", "/dev/serial/by-id/usb-Stick-if00"}
	for _, path := range devices {
		if !validSerialDevicePath(path) {
			t.Fatalf("rejected serial device path %q", path)
		}
	}
	_, _, d := catalogFixture(t)
	d.Containers[0].Devices = []docker.DeviceMapping{{PathOnHost: "{{serial-device}}", PathInContainer: "/dev/zwave", CgroupPermissions: "rw"}}
	if err := d.Validate(); err == nil {
		t.Fatal("serial mapping accepted without a declared parameter")
	}
	d.Parameters = append(d.Parameters, ServiceParameter{ID: serialDeviceParameter, Label: "UART", Type: "string"})
	if err := d.Validate(); err != nil {
		t.Fatal(err)
	}
	params := map[string]string{serialDeviceParameter: devices[3]}
	spec := serviceSpec(d, d.Containers[0], "", "", "", params)
	want := docker.DeviceMapping{PathOnHost: devices[3], PathInContainer: "/dev/zwave", CgroupPermissions: "rw"}
	if len(spec.HostConfig.Devices) != 1 || spec.HostConfig.Devices[0] != want {
		t.Fatalf("unexpected serial mapping: %+v", spec.HostConfig.Devices)
	}
	previous := ServicePlan{Definition: d, Parameters: params, DeviceGroup: "20"}
	target := ServicePlan{Definition: d, Parameters: params}
	if err := (&Manager{}).prepareServiceHostResources(context.Background(), nil, &target, &previous); err != nil || target.DeviceGroup != previous.DeviceGroup {
		t.Fatalf("update did not reuse the saved group for the same device: %v", err)
	}
}

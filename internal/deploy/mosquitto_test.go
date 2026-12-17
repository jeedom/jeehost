package deploy

import (
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeedom/jeehost/internal/docker"
)

const testBrokerReference = "docker.io/library/eclipse-mosquitto:2.0"

func TestMQTTManagerUsesTheGenericServiceLifecycle(t *testing.T) {
	m, engine, _ := catalogFixture(t)
	data, err := os.ReadFile("testdata/mqtt2-mosquitto.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = m.RegisterPluginService("mqtt2", "mosquitto", data); err != nil {
		t.Fatal(err)
	}
	var service ServiceDefinition
	for _, item := range m.Services() {
		if item.ID == "mosquitto" {
			service = item
			break
		}
	}
	if service.Definition == nil {
		t.Fatal("service declaration missing from the catalogue")
	}
	d := *service.Definition
	if err := runCatalog(m, d, "install", ServiceRequest{}); err == nil {
		t.Fatal("installed without plugin configuration")
	}
	root := t.TempDir()
	state := State{
		SchemaVersion: 1, ID: strings.Repeat("a", 32), Settings: DefaultSettings(),
		Phase: "ready", PinnedImage: Repository(DefaultImage) + "@" + testDigest,
		ImageID: testImageID, ContainerID: strings.Repeat("c", 64), Mode: "manual", Desired: "stopped",
	}
	if err = SaveState(m.StatePath, state); err != nil {
		t.Fatal(err)
	}
	engine.volumes[HTMLVolume] = docker.Volume{Name: HTMLVolume, Driver: "local", Labels: labels(state.ID, "html"), Mountpoint: root}
	brokerData := filepath.Join(root, "plugins/mqtt2/data/broker")
	for _, dir := range []string{brokerData, filepath.Join(root, "plugins/mqtt2/core/config")} {
		if err = os.MkdirAll(dir, 0770); err != nil {
			t.Fatal(err)
		}
	}
	if err = os.WriteFile(filepath.Join(root, d.JeedomConfig), []byte("listener 1883\n"), 0640); err != nil {
		t.Fatal(err)
	}
	persistence := filepath.Join(brokerData, "mosquitto.db")
	if err = os.WriteFile(persistence, []byte("retained-message"), 0640); err != nil {
		t.Fatal(err)
	}
	legacy := docker.Volume{Name: "jeehost-mosquitto-data", Driver: "local", Labels: labels("legacy", "mosquitto-data")}
	engine.volumes[legacy.Name] = legacy
	if status := service.Status(t.Context()); !status.ConfigReady || status.Installed {
		t.Fatal(status)
	}
	if err = runCatalog(m, d, "install", ServiceRequest{}); err != nil {
		t.Fatal(err)
	}
	container := engine.members["jeehost-mosquitto-broker"]
	if container.Config.User != "33:33" || !maps.Equal(container.Config.Labels, labels(container.Config.Labels["io.jeehost.instance"], "service-mosquitto-broker")) || len(container.HostConfig.PortBindings) != 2 {
		t.Fatal("unexpected generic MQTT service configuration", container.Config)
	}
	for _, action := range []string{"stop", "start", "restart", "recreate", "remove", "install"} {
		if err = runCatalog(m, d, action, ServiceRequest{}); err != nil {
			t.Fatal(action, err)
		}
	}
	got, err := os.ReadFile(persistence)
	if err != nil || string(got) != "retained-message" || !maps.Equal(engine.volumes[legacy.Name].Labels, legacy.Labels) {
		t.Fatal("service lifecycle altered persistence or the old volume", err)
	}
}

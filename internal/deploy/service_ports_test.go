package deploy

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"testing"

	"github.com/jeedom/jeego/internal/atomicfile"
	"github.com/jeedom/jeego/internal/docker"
)

func TestServicePortOverridesPersistAcrossLifecycleAndResume(t *testing.T) {
	m, e, d := catalogFixture(t)
	ports := map[string][]ServicePort{
		"app": {{Host: "9080", Container: 80, Address: "0.0.0.0"}, {Host: "9081", Container: 81, Protocol: "udp"}},
		"db":  {{Host: "16379", Container: 6379}},
	}
	if err := runCatalog(m, d, "install", ServiceRequest{Ports: ports}); err != nil {
		t.Fatal(err)
	}
	app := e.members["jeego-stack-app"]
	if app.HostConfig.PortBindings["80/tcp"][0].HostPort != "9080" || app.HostConfig.PortBindings["81/udp"][0].HostPort != "9081" {
		t.Fatal(app.HostConfig.PortBindings)
	}
	status := m.ServiceStatus(context.Background(), d)
	if len(status.Ports["app"]) != 2 || len(status.Containers[1].Ports) != 2 {
		t.Fatal(status)
	}
	for _, action := range []string{"recreate", "update", "stop", "start"} {
		if action == "update" {
			e.next = true
		}
		if err := runCatalog(m, d, action, ServiceRequest{}); err != nil {
			t.Fatal(action, err)
		}
		if e.members["jeego-stack-app"].HostConfig.PortBindings["81/udp"][0].HostPort != "9081" {
			t.Fatal("lost port bindings", action)
		}
	}
	updated, err := m.loadServiceState(d.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := runCatalog(m, d, "revert", ServiceRequest{Container: "app", Image: updated.Current.Members[1].ImageHistory[0].PinnedImage}); err != nil {
		t.Fatal(err)
	}
	if e.members["jeego-stack-app"].HostConfig.PortBindings["81/udp"][0].HostPort != "9081" {
		t.Fatal("image revert lost port bindings")
	}
	e.failCreate = "jeego-stack-app"
	if err := runCatalog(m, d, "configure", ServiceRequest{Ports: map[string][]ServicePort{"app": {}}}); err == nil {
		t.Fatal("failure not exercised")
	}
	s, err := m.loadServiceState(d.ID)
	if err != nil || s.Pending == nil || len(s.Pending.Ports["app"]) != 0 || len(s.Pending.Ports["db"]) != 1 {
		t.Fatal(s, err)
	}
	if err := runCatalog(m, d, "configure", ServiceRequest{Ports: ports}); err == nil {
		t.Fatal("changed ports during resume")
	}
	e.failCreate = ""
	if err := runCatalog(m, d, "recreate", ServiceRequest{}); err != nil {
		t.Fatal(err)
	}
	if len(e.members["jeego-stack-app"].HostConfig.PortBindings) != 0 || e.members["jeego-stack-db"].HostConfig.PortBindings["6379/tcp"][0].HostPort != "16379" {
		t.Fatal(e.members)
	}
	loaded, err := m.loadServiceState(d.ID)
	if err != nil || loaded.Pending != nil {
		t.Fatal(loaded, err)
	}
	if _, ok := loaded.Current.Ports["app"]; !ok {
		t.Fatal("explicitly empty bindings lost")
	}
}

func TestServicePortRequestValidationAndLocalAccess(t *testing.T) {
	_, _, d := catalogFixture(t)
	bad := []map[string][]ServicePort{
		{"unknown": {}}, {"app": {{Host: "0", Container: 80}}}, {"app": {{Host: "65536", Container: 80}}},
		{"app": {{Host: "8080", Container: 0}}}, {"app": {{Host: "8080", Container: 65536}}},
		{"app": {{Host: "{{port}}", Container: 80}}}, {"app": {{Host: "08080", Container: 80}}},
		{"app": {{Host: "8080", Container: 80, Protocol: "sctp"}}}, {"app": {{Host: "8080", Container: 80, Address: "localhost"}}},
		{"app": {{Host: "8080", Container: 80, Address: "0.0.0.0"}}, "db": {{Host: "8080", Container: 6379}}},
		{"app": {{Host: "8080", Container: 80, Address: "::1"}, {Host: "8080", Container: 81, Address: "0:0:0:0:0:0:0:1"}}},
	}
	for _, ports := range bad {
		if err := ValidateServiceRequest(d, "install", ServiceRequest{Ports: ports}); err == nil {
			t.Fatal("invalid ports accepted", ports)
		}
	}
	valid := map[string][]ServicePort{"app": {{Host: "8080", Container: 80}, {Host: "8080", Container: 81, Protocol: "udp"}}}
	if err := ValidateServiceRequest(d, "install", ServiceRequest{Ports: valid}); err != nil {
		t.Fatal(err)
	}
	if err := ValidateServiceRequest(d, "update", ServiceRequest{Ports: valid}); err == nil {
		t.Fatal("ports accepted during update")
	}
	d.Containers[1].Network = "host"
	d.Containers[1].Ports = nil
	if err := ValidateServiceRequest(d, "configure", ServiceRequest{Ports: map[string][]ServicePort{"app": {}}}); err == nil {
		t.Fatal("host bindings accepted")
	}
	definition, _ := mqttFixture(t)
	config := &MosquittoNetwork{Ports: []ServicePort{{Host: "1884", Container: 1883, Address: "0.0.0.0"}}}
	if err := validateMosquittoNetwork(definition, config); err != nil {
		t.Fatal(err)
	}
	spec := mosquittoSpec(definition, MosquittoState{Network: config})
	bindings := spec.HostConfig.PortBindings
	if len(bindings["1883/tcp"]) != 2 || bindings["1883/tcp"][1].HostIP != "127.0.0.1" || bindings["8883/tcp"][0].HostIP != "127.0.0.1" {
		t.Fatal(bindings)
	}
	if err := validateMosquittoNetwork(definition, &MosquittoNetwork{Ports: []ServicePort{{Host: "1883", Container: 9001}}}); err == nil {
		t.Fatal("reserved local access redirected")
	}
	if err := validateMosquittoNetwork(definition, &MosquittoNetwork{Ports: []ServicePort{}}); err != nil {
		t.Fatal("cannot remove editable bindings", err)
	}
}

func legacyBroker(t *testing.T) (*Manager, *brokerEngine) {
	m, e, _ := setupBroker(t)
	if err := runBroker(m, "install"); err != nil {
		t.Fatal(err)
	}
	s, err := m.loadMosquitto()
	if err != nil {
		t.Fatal(err)
	}
	s.Network = nil
	definition, _ := mqttFixture(t)
	want := mosquittoSpec(definition, s)
	e.broker.Config, e.broker.HostConfig = want.ContainerConfig, want.HostConfig
	if err := atomicfile.WriteJSON(m.mosquittoPath(), s); err != nil {
		t.Fatal(err)
	}
	return m, e
}

func TestMosquittoNetworkMigrationIsExplicitAndResumable(t *testing.T) {
	m, e := legacyBroker(t)
	oldID := e.broker.ID
	if status := m.MosquittoStatus(context.Background()); status.Containers[0].Network != "host" {
		t.Fatal(status)
	}
	if err := runBroker(m, "install"); err != nil || e.broker.ID != oldID || e.broker.HostConfig.NetworkMode != "host" {
		t.Fatal("implicit migration", err)
	}
	if _, err := m.Tasks.Run(context.Background(), "mosquitto-configure", m.mosquittoWork("configure", "", "", map[string][]ServicePort{})); err != nil || e.broker.HostConfig.NetworkMode != "host" {
		t.Fatal("omitting broker ports migrated networking", err)
	}
	if err := runBroker(m, "update"); err != nil || e.broker.HostConfig.NetworkMode != "host" {
		t.Fatal("image update migrated networking", err)
	}
	before, err := m.loadMosquitto()
	if err != nil {
		t.Fatal(err)
	}
	ports := map[string][]ServicePort{"broker": {{Host: "1884", Container: 1883, Address: "0.0.0.0"}}}
	e.createFailure = true
	_, err = m.Tasks.Run(context.Background(), "mosquitto-configure", m.mosquittoWork("configure", "", "", ports))
	if err == nil {
		t.Fatal("failure not exercised")
	}
	pending, err := m.loadMosquitto()
	if err != nil || pending.Network == nil || pending.Network.Ports[0].Host != "1884" {
		t.Fatal(pending, err)
	}
	e.createFailure = false
	if err := runBroker(m, "recreate"); err != nil {
		t.Fatal(err)
	}
	after, err := m.loadMosquitto()
	if err != nil || after.Network == nil || after.ID != before.ID || !reflect.DeepEqual(before.ImageHistory, after.ImageHistory) || after.PinnedImage != before.PinnedImage || len(e.volumeRemoves) != 0 {
		t.Fatal(after, err)
	}
	if e.broker.HostConfig.NetworkMode != "jeego-mosquitto" || e.broker.HostConfig.PortBindings["1883/tcp"][0].HostPort != "1884" || len(e.broker.HostConfig.PortBindings["8883/tcp"]) != 1 {
		t.Fatal(e.broker.HostConfig)
	}
	if err := runBroker(m, "install"); err != nil || e.broker.HostConfig.PortBindings["1883/tcp"][0].HostPort != "1884" {
		t.Fatal("MQTT2 install reset ports", err)
	}
}

func TestMosquittoMigrationPortConflictRestoresLegacyBroker(t *testing.T) {
	m, e := legacyBroker(t)
	oldID := e.broker.ID
	m.CheckServicePorts = func(ServicePlan, map[string]docker.Container) error { return errors.New("port occupied") }
	_, err := m.Tasks.Run(context.Background(), "mosquitto-configure", m.mosquittoWork("configure", "", "", map[string][]ServicePort{"broker": {{Host: "1884", Container: 1883}}}))
	if err == nil || e.broker == nil || e.broker.ID != oldID || !e.broker.State.Running || e.broker.HostConfig.NetworkMode != "host" {
		t.Fatal("legacy broker not restored", err, e.broker)
	}
	if err := runBroker(m, "remove"); err != nil {
		t.Fatal(err)
	}
	s, err := m.loadMosquitto()
	if err != nil || s.Replacement != nil || s.ContainerID != "" {
		t.Fatal(s, err)
	}
}

func TestMosquittoMigrationAdoptsLostCreateResponse(t *testing.T) {
	m, e := legacyBroker(t)
	e.loseCreateResponse = true
	_, err := m.Tasks.Run(context.Background(), "mosquitto-configure", m.mosquittoWork("configure", "", "", map[string][]ServicePort{"broker": {{Host: "1884", Container: 1883}}}))
	if err == nil || e.broker == nil {
		t.Fatal("failure not exercised", err)
	}
	created := e.broker.ID
	if err := runBroker(m, "recreate"); err != nil {
		t.Fatal(err)
	}
	// Recreate may explicitly replace a successfully adopted container; it must
	// retain the chosen network and never reject its own data-volume consumer.
	s, err := m.loadMosquitto()
	if err != nil || s.Network == nil || s.Network.Ports[0].Host != "1884" || created == "" || !e.broker.State.Running {
		t.Fatal(s, err)
	}
}

func TestMosquittoBridgeRejectsHostBoundListenerBeforeStopping(t *testing.T) {
	m, e := legacyBroker(t)
	s, err := m.loadMosquitto()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.ConfigRoot, "plugins/mqtt2/data/mosquitto.conf"), []byte(mqttConfigHeader+"listener 1883 127.0.0.1\n"), 0640); err != nil {
		t.Fatal(err)
	}
	stops := e.stops
	_, err = m.Tasks.Run(context.Background(), "mosquitto-configure", m.mosquittoWork("configure", "", "", map[string][]ServicePort{"broker": {}}))
	if err == nil || e.stops != stops || !e.broker.State.Running {
		t.Fatal("incompatible listener interrupted broker", err)
	}
}

func TestLegacyMosquittoAcceptsDockerEmptyPortBindings(t *testing.T) {
	m, e := legacyBroker(t)
	// Docker inspect serializes a host-network broker's empty port bindings as
	// an object. JSON decoding creates a non-nil empty map, unlike our spec.
	if err := json.Unmarshal([]byte(`{"PortBindings":{}}`), &e.broker.HostConfig); err != nil {
		t.Fatal(err)
	}
	s, err := m.loadMosquitto()
	if err != nil {
		t.Fatal(err)
	}
	if err := validateMosquitto(*e.broker, s); err != nil {
		t.Fatal("valid pre-0.15.2 broker rejected", err)
	}
	if status := m.MosquittoStatus(context.Background()); status.Status != "running" || status.Error != "" {
		t.Fatal(status)
	}
	if err := runBroker(m, "restart"); err != nil {
		t.Fatal(err)
	}
	if e.broker.HostConfig.NetworkMode != "host" {
		t.Fatal("restart migrated the broker")
	}
	// Une dérive des ports n’est pas une preuve d’appartenance : elle est
	// acceptée, et l’absence de `network` garde le broker hôte sans migration.
	e.broker.HostConfig.PortBindings["1883/tcp"] = []docker.PortBinding{{HostIP: "0.0.0.0", HostPort: "1884"}}
	if err := validateMosquitto(*e.broker, s); err != nil {
		t.Fatal("port drift rejected", err)
	}
	if err := runBroker(m, "restart"); err != nil {
		t.Fatal(err)
	}
	if after, err := m.loadMosquitto(); err != nil || after.Network != nil || e.broker.HostConfig.NetworkMode != "host" {
		t.Fatal("port drift migrated the legacy broker", err)
	}
}

func TestServiceAcceptsDockerEmptyBindingsAndModifiedPorts(t *testing.T) {
	m, e, d := catalogFixture(t)
	if err := runCatalog(m, d, "install", ServiceRequest{}); err != nil {
		t.Fatal(err)
	}
	db := e.members["jeego-stack-db"]
	if err := json.Unmarshal([]byte(`{"PortBindings":{}}`), &db.HostConfig); err != nil {
		t.Fatal(err)
	}
	e.members["jeego-stack-db"] = db
	if status := m.ServiceStatus(context.Background(), d); status.Status != "running" || status.Error != "" {
		t.Fatal(status)
	}
	if err := runCatalog(m, d, "restart", ServiceRequest{}); err != nil {
		t.Fatal(err)
	}
	app := e.members["jeego-stack-app"]
	app.HostConfig.PortBindings["80/tcp"][0].HostPort = "8081"
	e.members["jeego-stack-app"] = app
	if status := m.ServiceStatus(context.Background(), d); status.Status != "running" || status.Error != "" {
		t.Fatal("port drift reported as conflict", status)
	}
	if err := runCatalog(m, d, "restart", ServiceRequest{}); err != nil {
		t.Fatal("port drift blocked restart", err)
	}
	if err := runCatalog(m, d, "recreate", ServiceRequest{Confirm: true}); err != nil {
		t.Fatal(err)
	}
	if got := e.members["jeego-stack-app"].HostConfig.PortBindings["80/tcp"][0].HostPort; got != "8080" {
		t.Fatal("recreate did not restore the stored port", got)
	}
}

func TestServicePortConflictIsCheckedBeforeStopping(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skip(err)
	}
	defer listener.Close()
	port := strconv.Itoa(listener.Addr().(*net.TCPAddr).Port)
	m, e, d := catalogFixture(t)
	if err := runCatalog(m, d, "install", ServiceRequest{}); err != nil {
		t.Fatal(err)
	}
	m.CheckServicePorts = nil
	if err := runCatalog(m, d, "configure", ServiceRequest{Ports: map[string][]ServicePort{"app": {{Host: port, Container: 80}}}}); err == nil || e.stops != 0 {
		t.Fatal("port conflict stopped a service", err, e.stops)
	}
	// A recognized wildcard binding already occupies the local address too.
	current := docker.Container{}
	current.State.Running = true
	current.HostConfig.PortBindings = map[string][]docker.PortBinding{"80/tcp": {{HostIP: "0.0.0.0", HostPort: port}}}
	plan := ServicePlan{Definition: d, Parameters: map[string]string{"port": port}}
	if err := m.checkServicePorts(plan, map[string]docker.Container{"owned": current}); err != nil {
		t.Fatal("owned overlapping binding rejected", err)
	}
}

package deploy

import (
	"context"
	"encoding/json"
	"net"
	"strconv"
	"testing"

	"github.com/jeedom/jeehost/internal/docker"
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
	app := e.members["jeehost-stack-app"]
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
		if e.members["jeehost-stack-app"].HostConfig.PortBindings["81/udp"][0].HostPort != "9081" {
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
	if e.members["jeehost-stack-app"].HostConfig.PortBindings["81/udp"][0].HostPort != "9081" {
		t.Fatal("image revert lost port bindings")
	}
	e.failCreate = "jeehost-stack-app"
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
	if len(e.members["jeehost-stack-app"].HostConfig.PortBindings) != 0 || e.members["jeehost-stack-db"].HostConfig.PortBindings["6379/tcp"][0].HostPort != "16379" {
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
	_, _, definition := catalogFixture(t)
	app := &definition.Containers[1]
	app.LocalPorts = []ServicePort{{Host: "8081", Container: 80}}
	overrides := map[string][]ServicePort{"app": {{Host: "8082", Container: 80, Address: "0.0.0.0"}}}
	configured, err := serviceWithPorts(definition, nil, overrides)
	if err != nil {
		t.Fatal(err)
	}
	bindings := serviceSpec(configured, configured.Containers[1], "instance", "test-image", "", nil).HostConfig.PortBindings
	if len(bindings["80/tcp"]) != 2 || bindings["80/tcp"][1].HostIP != "127.0.0.1" || bindings["80/tcp"][1].HostPort != "8081" {
		t.Fatal(bindings)
	}
	if _, err := serviceWithPorts(definition, nil, map[string][]ServicePort{"app": {{Host: "8081", Container: 90}}}); err == nil {
		t.Fatal("reserved local access redirected")
	}
}

func TestServiceAcceptsDockerEmptyBindingsAndModifiedPorts(t *testing.T) {
	m, e, d := catalogFixture(t)
	if err := runCatalog(m, d, "install", ServiceRequest{}); err != nil {
		t.Fatal(err)
	}
	db := e.members["jeehost-stack-db"]
	if err := json.Unmarshal([]byte(`{"PortBindings":{}}`), &db.HostConfig); err != nil {
		t.Fatal(err)
	}
	e.members["jeehost-stack-db"] = db
	if status := m.ServiceStatus(context.Background(), d); status.Status != "running" || status.Error != "" {
		t.Fatal(status)
	}
	if err := runCatalog(m, d, "restart", ServiceRequest{}); err != nil {
		t.Fatal(err)
	}
	app := e.members["jeehost-stack-app"]
	app.HostConfig.PortBindings["80/tcp"][0].HostPort = "8081"
	e.members["jeehost-stack-app"] = app
	if status := m.ServiceStatus(context.Background(), d); status.Status != "running" || status.Error != "" {
		t.Fatal("port drift reported as conflict", status)
	}
	if err := runCatalog(m, d, "restart", ServiceRequest{}); err != nil {
		t.Fatal("port drift blocked restart", err)
	}
	if err := runCatalog(m, d, "recreate", ServiceRequest{Confirm: true}); err != nil {
		t.Fatal(err)
	}
	if got := e.members["jeehost-stack-app"].HostConfig.PortBindings["80/tcp"][0].HostPort; got != "8080" {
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

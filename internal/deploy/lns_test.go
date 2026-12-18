package deploy

import (
	"context"
	"reflect"
	"testing"
)

func TestLNSStackLifecycleAndIndependentPorts(t *testing.T) {
	m, e, _ := catalogFixture(t)
	d := registerServiceFixture(t, m, "lns", "lns")
	if len(d.Containers) != 7 {
		t.Fatal("LNS must be a standalone stack", d)
	}
	if err := runCatalog(m, d, "install", ServiceRequest{}); err != nil {
		t.Fatal(err)
	}
	if report := m.ServiceStatus(context.Background(), d); report.Status != "running" || len(report.Containers) != 7 || len(report.Volumes) != 5 || report.Volumes["postgres-data"] != "jeehost-lns-postgres-data" {
		t.Fatal(report)
	}
	for _, key := range []string{"postgres", "redis"} {
		if len(e.members["jeehost-lns-"+key].HostConfig.PortBindings) != 0 {
			t.Fatal("databases should remain on the private network")
		}
	}
	for _, c := range e.members {
		if c.HostConfig.NetworkMode != "jeehost-lns" {
			t.Fatal("unexpected network", c)
		}
		for _, mount := range c.HostConfig.Mounts {
			if mount.Type == "bind" || (mount.Source == "jeehost-lns-config" && c.Name != "/jeehost-lns-postgres" && !mount.ReadOnly) {
				t.Fatal("configuration must be independent of Jeedom and read-only for clients", c)
			}
		}
	}
	for _, tc := range []struct{ key, target, host, address string }{
		{"mosquitto", "1883/tcp", "1884", "127.0.0.1"},
		{"chirpstack", "8080/tcp", "8080", "0.0.0.0"},
		{"gateway-bridge", "1700/udp", "1700", "0.0.0.0"},
		{"basicstation", "3001/tcp", "3001", "0.0.0.0"},
		{"rest-api", "8090/tcp", "8090", "127.0.0.1"},
	} {
		bindings := e.members["jeehost-lns-"+tc.key].HostConfig.PortBindings[tc.target]
		if len(bindings) != 1 || bindings[0].HostPort != tc.host || bindings[0].HostIP != tc.address {
			t.Fatal(tc.key, bindings)
		}
	}
	volumes := len(e.volumes)
	command := e.members["jeehost-lns-postgres"].Config.Cmd
	if err := runCatalog(m, d, "configure", ServiceRequest{Parameters: map[string]string{"api-port": "8088", "mqtt-port": "1888"}}); err != nil {
		t.Fatal(err)
	}
	if e.members["jeehost-lns-chirpstack"].HostConfig.PortBindings["8080/tcp"][0].HostPort != "8088" || !reflect.DeepEqual(command, e.members["jeehost-lns-postgres"].Config.Cmd) {
		t.Fatal("published ports must not change internal listeners or bootstrap")
	}
	for _, action := range []string{"stop", "start", "recreate", "remove", "install"} {
		if err := runCatalog(m, d, action, ServiceRequest{}); err != nil {
			t.Fatal(action, err)
		}
	}
	if len(e.volumes) != volumes || len(e.volumeRemoves) != 0 {
		t.Fatal("persistent LNS data was replaced")
	}
}

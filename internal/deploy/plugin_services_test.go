package deploy

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func serviceFixture(t *testing.T, id string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "plugin-"+id+".json"))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func registerServiceFixture(t *testing.T, m *Manager, plugin, id string) ServiceManifest {
	t.Helper()
	if err := m.RegisterPluginService(plugin, id, serviceFixture(t, id)); err != nil {
		t.Fatal(err)
	}
	definition, err := m.loadServiceDefinition(id)
	if err != nil {
		t.Fatal(err)
	}
	return definition
}

func TestPluginServiceDefinitionCanBeAppliedToExistingDeployment(t *testing.T) {
	m, engine, _ := catalogFixture(t)
	d := ServiceManifest{
		SchemaVersion: 1, ID: "third-party-service", Name: "Third party",
		Containers: []ServiceContainer{{
			ID: "app", Image: "docker.io/library/redis:7",
			Mounts: []ServiceMount{{Type: "volume", Source: "data", Target: "/data"}},
		}},
	}
	send := func(owner string) error {
		data, err := json.Marshal(d)
		if err != nil {
			t.Fatal(err)
		}
		return m.RegisterPluginService(owner, d.ID, data)
	}
	// Simulate a service installed before plugin ownership was recorded.
	if err := runCatalog(m, d, "install", ServiceRequest{}); err != nil {
		t.Fatal(err)
	}
	state, err := m.loadServiceState(d.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := send("new_plugin"); err != nil {
		t.Fatal(err)
	}
	d.Containers[0].Image = "docker.io/library/redis:8"
	d.Containers[0].Command = []string{"redis-server", "--appendonly", "yes"}
	if err := send("new_plugin"); err != nil {
		t.Fatal(err)
	}
	if err := send("other_plugin"); !errors.Is(err, ErrServiceDefinitionConflict) {
		t.Fatalf("another plugin could replace the definition: %v", err)
	}
	for _, service := range m.Services() {
		if service.ID != d.ID {
			continue
		}
		if service.Definition.Containers[0].Image != "docker.io/library/redis:7" {
			t.Fatal("registration changed the deployed definition")
		}
		work, err := PrepareServiceWork(service, "configure", ServiceRequest{ApplyDefinition: true, Confirm: true})
		if err != nil {
			t.Fatal(err)
		}
		if _, err = m.Tasks.Run(t.Context(), "apply-plugin-manifest", work); err != nil {
			t.Fatal(err)
		}
	}
	current, err := m.loadServiceState(d.ID)
	if err != nil {
		t.Fatal(err)
	}
	if current.ID != state.ID || current.Current.Definition.Owner != "new_plugin" ||
		current.Current.Members[0].Reference != "docker.io/library/redis:8" ||
		len(engine.volumes) != 1 || !current.PreparedVolumes["data"] {
		t.Fatalf("definition update did not preserve the deployment and its data: %+v", current)
	}
}

func TestPluginServiceRejectsForbiddenHostResources(t *testing.T) {
	m, _, _ := catalogFixture(t)
	for _, tc := range []struct{ name, fields string }{
		{"host directory", `"mounts":[{"type":"bind","source":"/etc","target":"/host"}]`},
		{"other plugin data", `"mounts":[{"type":"bind","source":"jeedom:plugins/other/data","target":"/data"}]`},
		{"root D-Bus", `"mounts":[{"type":"bind","source":"/run/dbus","target":"/run/dbus","read_only":true}]`},
		{"admin capability", `"capabilities":["SYS_ADMIN"]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := []byte(`{"schema_version":1,"id":"third-party","name":"Third party","containers":[{"id":"app","image":"docker.io/library/redis:7",` + tc.fields + `}]}`)
			if err := m.RegisterPluginService("owner", "third-party", data); err == nil {
				t.Fatal("forbidden host resource was accepted")
			}
		})
	}
}

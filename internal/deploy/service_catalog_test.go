package deploy

import (
	"context"
	"encoding/json"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/jeedom/jeehost/internal/docker"
)

// Mutate every populated reference, including nested slices/maps/pointers. This
// also catches new mutable manifest fields accidentally omitted from the clone.
func mutateManifestValue(v reflect.Value) {
	switch v.Kind() {
	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			mutateManifestValue(v.Field(i))
		}
	case reflect.Slice:
		for i := 0; i < v.Len(); i++ {
			mutateManifestValue(v.Index(i))
		}
	case reflect.Pointer:
		if !v.IsNil() {
			mutateManifestValue(v.Elem())
		}
	case reflect.Map:
		for _, key := range v.MapKeys() {
			value := reflect.New(v.Type().Elem()).Elem()
			value.Set(v.MapIndex(key))
			mutateManifestValue(value)
			v.SetMapIndex(key, value)
		}
	case reflect.String:
		v.SetString(v.String() + " changed")
	case reflect.Int:
		v.SetInt(v.Int() + 1)
	case reflect.Bool:
		v.SetBool(!v.Bool())
	}
}

func TestCloneServiceManifestOwnsAllMutableValues(t *testing.T) {
	minimum, maximum := 1, 10
	d := ServiceManifest{
		Parameters: []ServiceParameter{{Min: &minimum, Max: &maximum, Choices: []string{"one"}}},
		Containers: []ServiceContainer{{
			Entrypoint: []string{"run"}, Command: []string{"serve"}, Capabilities: []string{"NET_ADMIN"},
			Devices: []docker.DeviceMapping{{PathOnHost: "/dev/net/tun"}}, Web: &ServiceWeb{Port: 8080},
			Environment: map[string]string{"KEY": "value"}, DependsOn: []string{"db"},
			Ports: []ServicePort{{Container: 8080}}, LocalPorts: []ServicePort{{Container: 8081}},
			Mounts: []ServiceMount{{Type: "volume", Target: "/data"}},
		}},
	}
	before, _ := json.Marshal(d)
	copy := cloneServiceManifest(d)
	if !reflect.DeepEqual(d, copy) {
		t.Fatal("clone altered the definition")
	}
	mutateManifestValue(reflect.ValueOf(&copy).Elem())
	after, _ := json.Marshal(d)
	if string(before) != string(after) {
		t.Fatal("changing a request's definition altered the shared manifest")
	}
}

func TestBuiltinServiceManifestsAreIndependentAcrossCallers(t *testing.T) {
	baseline, err := loadServiceManifests("")
	if err != nil {
		t.Fatal(err)
	}
	for range 8 {
		t.Run("caller", func(t *testing.T) {
			t.Parallel()
			definitions, err := loadServiceManifests("")
			if err != nil || !reflect.DeepEqual(definitions, baseline) {
				t.Fatal("shared catalogue was modified", err)
			}
			mutateManifestValue(reflect.ValueOf(&definitions).Elem())
		})
	}
}

func TestExpandServicePreservesLiteralValuesAndOnlyExpandsValidVariables(t *testing.T) {
	values := map[string]string{"port": "8080", "name": "Été $1 {{port}}"}
	for _, tc := range []struct{ input, want string }{
		{"", ""},
		{"redis:7-alpine", "redis:7-alpine"},
		{"db:{{port}}/{{port}}", "db:8080/8080"},
		{"{{name}}", "Été $1 {{port}}"},
		{"{{unknown}}", ""},
		{"{{UPPER}}/{{bad_key}}/{{}}", "{{UPPER}}/{{bad_key}}/{{}}"},
		{"avant {{{port}}} après", "avant {8080} après"},
	} {
		if got := expandService(tc.input, values); got != tc.want {
			t.Errorf("expandService(%q) = %q, want %q", tc.input, got, tc.want)
		}
	}
}

func BenchmarkExpandService(b *testing.B) {
	values := map[string]string{"port": "8080", "host": "db"}
	for _, value := range []string{"docker.io/library/redis:7-alpine", "{{host}}:{{port}}/{{host}}"} {
		b.Run(value, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				_ = expandService(value, values)
			}
		})
	}
}

func BenchmarkLoadBuiltinServiceManifests(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		if _, err := loadServiceManifests(""); err != nil {
			b.Fatal(err)
		}
	}
}

func TestMatterServerManagesImageDataAndListensLocally(t *testing.T) {
	m, _, _ := catalogFixture(t)
	service := registerServiceFixture(t, m, "jeematter", "matter-server")
	if len(service.Containers) != 1 {
		t.Fatalf("Matter Server containers: %v", service.Containers)
	}
	container := service.Containers[0]
	if container.Image != "ghcr.io/matter-js/matterjs-server:latest" {
		t.Fatalf("Unexpected Matter Server image: %s", container.Image)
	}
	if container.Network != "host" || container.Environment["LISTEN_ADDRESS"] != "127.0.0.1" ||
		container.Environment["PORT"] != "5580" || container.Environment["STORAGE_PATH"] != "/data" ||
		container.Environment["DISABLE_DASHBOARD"] != "true" || container.DisableHealthcheck ||
		len(container.Ports) != 0 || len(container.LocalPorts) != 0 || container.Web != nil {
		t.Fatalf("Unexpected Matter Server networking or health settings: %+v", container)
	}

	var image docker.Image
	image.Config.Volumes = map[string]struct{}{"/data": {}}
	container.Mounts = serviceImageMounts(container, image)
	values, err := service.Values(nil)
	if err != nil {
		t.Fatal(err)
	}
	spec := serviceSpec(service, container, "installation", container.Image, "", values)
	mounts := spec.HostConfig.Mounts
	if len(mounts) != 1 || mounts[0].Type != "volume" || mounts[0].Target != "/data" ||
		mounts[0].Source != serviceVolume(service, serviceImageVolumeKey(container.ID, "/data")) ||
		mounts[0].ReadOnly || mounts[0].VolumeOptions != nil {
		t.Fatalf("Matter Server must keep its managed, Docker-initialized data volume: %+v", mounts)
	}
	values, err = service.Values(map[string]string{"bluetooth-adapter": "0"})
	if err != nil {
		t.Fatal(err)
	}
	spec = serviceSpec(service, container, "installation", container.Image, "", values)
	mounts = spec.HostConfig.Mounts
	if len(mounts) != 2 || mounts[0].Type != "bind" || mounts[0].Source != "/run/dbus" ||
		mounts[0].Target != "/run/dbus" || !mounts[0].ReadOnly || mounts[1].Source != serviceVolume(service, serviceImageVolumeKey(container.ID, "/data")) {
		t.Fatalf("Matter Server with BLE must mount D-Bus and keep its data volume: %+v", mounts)
	}
	if !slices.Contains(spec.Env, "BLUETOOTH_ADAPTER=0") || !slices.Contains(spec.Env, "NOBLE_BINDINGS=dbus") || spec.User != "1000:1000" || !slices.Equal(spec.HostConfig.SecurityOpt, []string{"no-new-privileges"}) || len(spec.HostConfig.CapAdd) != 0 {
		t.Fatalf("Unexpected Matter Server BLE configuration: %+v", spec)
	}
}

func TestConditionalBindRequiresItsSourceOnlyWhenEnabled(t *testing.T) {
	d := ServiceManifest{Containers: []ServiceContainer{{
		Network: "host",
		Mounts: []ServiceMount{{
			Type: "bind", Source: filepath.Join(t.TempDir(), "missing"), Target: "/run/dbus",
			ReadOnly: true, WhenParameter: "bluetooth-adapter",
		}},
	}}}
	m := Manager{}
	state := ServiceState{}
	plan := ServicePlan{Definition: d}
	if err := m.validateServiceResources(context.Background(), nil, &state, plan, false, false); err != nil {
		t.Fatalf("Bluetooth disabled: %v", err)
	}
	plan.Parameters = map[string]string{"bluetooth-adapter": "0"}
	if err := m.validateServiceResources(context.Background(), nil, &state, plan, false, false); err == nil {
		t.Fatal("enabled Bluetooth must require its D-Bus mount")
	}
}

func serviceSpec(d ServiceManifest, c ServiceContainer, id, pinned, root string, values map[string]string) docker.Create {
	var r ServiceResources
	d.Containers = []ServiceContainer{c}
	r.extend(d, defaultServicePrefix)
	return r.spec(d, c, id, pinned, root, values)
}

func serviceName(d ServiceManifest, c ServiceContainer) string {
	return "jeehost-" + d.ID + "-" + c.ID
}
func serviceVolume(d ServiceManifest, key string) string { return "jeehost-" + d.ID + "-" + key }

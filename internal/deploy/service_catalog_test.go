package deploy

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/jeedom/jeego/internal/docker"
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

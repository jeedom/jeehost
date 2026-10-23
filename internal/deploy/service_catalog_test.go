package deploy

import "testing"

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

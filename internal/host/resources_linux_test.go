package host

import (
	"os"
	"path/filepath"
	"testing"
)

func TestHostResourcesUseDeltasAvailableMemoryAndRecoverFromMissingSamples(t *testing.T) {
	root := t.TempDir()
	var inspector Inspector
	write := func(name, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("stat", "cpu 100 0 50 800 50 0 0 0 20 0\ncpu0 0\ncpu1 0\n")
	write("meminfo", "MemTotal: 8192 kB\nMemAvailable: 6144 kB\nMemFree: 100 kB\n")
	r := inspector.sample(root)
	if r.CPUPercent != nil || r.CPUCount != 2 || r.MemoryBytes == nil || *r.MemoryBytes != 2048*1024 || r.MemoryTotalBytes != 8192*1024 || *r.MemoryPercent != 25 {
		t.Fatal(r)
	}
	write("stat", "cpu 125 0 75 850 50 0 0 0 25 0\ncpu0 0\ncpu1 0\n")
	r = inspector.sample(root)
	if r.CPUPercent == nil || *r.CPUPercent != 50 {
		t.Fatal("guest counted twice or wrong host normalization", r)
	}
	write("stat", "cpu 125 0 75 950 50 0 0 0 25 0\ncpu0 0\ncpu1 0\n")
	r = inspector.sample(root)
	if r.CPUPercent == nil || *r.CPUPercent != 0 {
		t.Fatal("idle CPU shown as unavailable", r)
	}
	os.Remove(filepath.Join(root, "stat"))
	r = inspector.sample(root)
	if r.CPUPercent != nil || r.MemoryBytes == nil {
		t.Fatal("CPU failure hid memory", r)
	}
	write("stat", "cpu 125 0 75 1000 50 0 0 0\n")
	r = inspector.sample(root)
	if r.CPUPercent != nil {
		t.Fatal("CPU bridged an unknown interval", r)
	}
	write("stat", "cpu 1 0 1 1 0 0 0 0\n")
	r = inspector.sample(root)
	if r.CPUPercent != nil {
		t.Fatal("reset counters yielded CPU percentage", r)
	}
	write("meminfo", "MemTotal: 8192 kB\n")
	r = inspector.sample(root)
	if r.MemoryBytes != nil {
		t.Fatal("missing available memory shown as zero", r)
	}
}

func TestMalformedHostCountersNeverProducePlausibleMeasurements(t *testing.T) {
	for _, content := range []string{"", "cpu 1 2 3", "cpu 1 2 x 4", "cpu 18446744073709551615 1 2 3"} {
		if _, _, ok := parseCPU(content); ok {
			t.Fatal(content)
		}
	}
	for _, content := range []string{"MemTotal: 0 kB\nMemAvailable: 0 kB", "MemTotal: 5 kB\nMemAvailable: 6 kB", "MemTotal: -5 kB\nMemAvailable: 0 kB", "MemTotal: 5 B\nMemAvailable: 0 kB"} {
		if _, _, ok := parseMemory(content); ok {
			t.Fatal(content)
		}
	}
}

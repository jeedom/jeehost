package host

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLunaBatteryPercent(t *testing.T) {
	for _, tc := range []struct {
		name, machine, content string
		want                   int
	}{
		{"empty battery", "Luna", "0\n", 0},
		{"full battery", "Luna", "100\n", 100},
		{"missing sensor", "Luna", "", -1},
		{"invalid reading", "Luna", "unknown\n", -1},
		{"out of range", "Luna", "101\n", -1},
		{"other machine", "Raspberry Pi", "75\n", -1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			if tc.content != "" {
				hardwareFixture(t, root, "sys/class/power_supply/bq27546-2/capacity", tc.content)
			}
			inspector := Inspector{machineType: tc.machine}
			got := inspector.batteryPercent(root)
			if tc.want < 0 {
				if got != nil {
					t.Fatalf("unavailable capacity, got %d", *got)
				}
			} else if got == nil || *got != tc.want {
				t.Fatalf("expected capacity %d, got %v", tc.want, got)
			}
		})
	}
}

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

package luna

import (
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

func TestRingTransitionsAndPartialWrite(t *testing.T) {
	ring := &Ring{dir: t.TempDir()}
	segment := func(i int) string { return filepath.Join(ring.dir, "luna:rgb:ring"+strconv.Itoa(i)) }
	for i := 0; i < 6; i++ {
		if err := os.Mkdir(segment(i), 0700); err != nil {
			t.Fatal(err)
		}
		for attr, value := range map[string]string{"multi_intensity": "8 8 0", "trigger": "timer", "max_brightness": "50\n", "brightness": "0"} {
			if err := os.WriteFile(filepath.Join(segment(i), attr), []byte(value), 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	check := func(attr, want string) {
		t.Helper()
		for i := 0; i < 6; i++ {
			got, err := os.ReadFile(filepath.Join(segment(i), attr))
			if err != nil || string(got) != want {
				t.Fatalf("ring%d/%s = %q, want %q, err %v", i, attr, got, want, err)
			}
		}
	}
	show := func(state RingState) { ring.Show(state, slog.Default()) }
	show(BlinkGreen)
	check("multi_intensity", "0 8 0")
	check("trigger", "timer")
	show(SolidGreen)
	check("trigger", "none")
	check("brightness", "50\n")
	// A late or lost segment must not leave part of the ring in the wrong color.
	last := segment(5)
	if err := os.Rename(last, last+".absent"); err != nil {
		t.Fatal(err)
	}
	show(SolidRed)
	if err := os.Rename(last+".absent", last); err != nil {
		t.Fatal(err)
	}
	show(SolidGreen)
	check("multi_intensity", "0 8 0")
	show(SolidRed)
	check("multi_intensity", "8 0 0")
	check("trigger", "none")
	show(RingOff)
	check("brightness", "0")
	show(BlinkGreen)
	check("trigger", "timer")
	// A subsequent observation of the same state leaves external adjustments alone.
	attr := filepath.Join(segment(0), "multi_intensity")
	if err := os.WriteFile(attr, []byte("1 2 3"), 0600); err != nil {
		t.Fatal(err)
	}
	show(BlinkGreen)
	if got, err := os.ReadFile(attr); err != nil || string(got) != "1 2 3" {
		t.Fatalf("unchanged observation rewrote the ring: %q, %v", got, err)
	}
}

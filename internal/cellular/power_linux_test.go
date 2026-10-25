package cellular

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestLunaPowerDoesNotTouchDetectedModem(t *testing.T) {
	m, _ := setup(t)
	m.IsLuna = func() bool { return true }
	// A stale page can still submit power while an unconfigured modem is present.
	// Keep sentinel values so any attempt to touch a rail or reset pin is visible.
	for _, name := range []string{"ltepwr", "lteldo", "lterst"} {
		path := m.path("/sys/class/leds/" + name + "/brightness")
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("sentinel\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := m.Tasks.Run(context.Background(), "cellular-power", m.PowerWork()); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"ltepwr", "lteldo", "lterst"} {
		data, err := os.ReadFile(m.path("/sys/class/leds/" + name + "/brightness"))
		if err != nil || string(data) != "sentinel\n" {
			t.Fatal("detected modem received a hardware power/reset command", name, string(data), err)
		}
	}
	if r := m.Status(); !r.LunaPower || len(r.Modems) != 1 || r.Settings != nil {
		t.Fatal("power capability was confused with backup configuration", r)
	}
}

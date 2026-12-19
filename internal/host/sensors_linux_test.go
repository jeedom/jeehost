package host

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSyncSensors(t *testing.T) {
	root := t.TempDir()
	write := func(name, value string) {
		path := filepath.Join(root, "sys/class", name)
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(value+"\n"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	write("power_supply/bq25890-charger-0/online", "0")
	write("thermal/thermal_zone0/type", "cpu-thermal")
	write("thermal/thermal_zone0/temp", "53250")
	i := Inspector{machineType: "Luna"}
	var r Resources
	i.sampleSensors(root, &r)
	if r.Power != "battery" || r.Temperature == nil || *r.Temperature != 53 {
		t.Fatal(r)
	}
	write("power_supply/bq25890-charger-0/online", "unavailable")
	write("thermal/thermal_zone0/temp", "999999")
	r = Resources{}
	i.sampleSensors(root, &r)
	if r.Power != "" || r.Temperature != nil {
		t.Fatal(r)
	}
}

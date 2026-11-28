package host

import "path/filepath"

// BatteryDetails contains the readable Linux power_supply attributes in sysfs units.
// Read each attribute independently: one unavailable I²C reading must not hide the rest.
type BatteryDetails struct {
	Gauge   map[string]string `json:"gauge"`
	Charger map[string]string `json:"charger"`
}

func supplyReadings(root, pattern string, attributes ...string) map[string]string {
	values := make(map[string]string)
	dirs, _ := filepath.Glob(filepath.Join(root, "sys/class/power_supply", pattern))
	if len(dirs) != 1 {
		return values
	}
	for _, name := range attributes {
		if value := hardwareText(filepath.Join(dirs[0], name)); value != "" {
			values[name] = value
		}
	}
	return values
}

// Battery reads the Luna gauges only when the web user requests their details.
func (c *Controller) Battery() (BatteryDetails, bool) {
	if kind, _ := detectMachine(c.Root); kind != "Luna" {
		return BatteryDetails{}, false
	}
	return BatteryDetails{
		Gauge: supplyReadings(c.Root, "bq27546-*",
			"capacity", "status", "health", "present", "voltage_now", "current_now", "power_avg", "temp",
			"time_to_empty_now", "charge_now", "charge_full", "charge_full_design", "cycle_count", "technology"),
		Charger: supplyReadings(c.Root, "bq25890-charger-*",
			"online", "status", "health", "charge_type", "model_name", "current_now", "voltage_now",
			"temp", "input_current_limit", "constant_charge_current", "constant_charge_voltage"),
	}, true
}

package host

import (
	"bufio"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Host CPU is normalized to 0..100% for the whole machine, like container CPU.
type Resources struct {
	Power            string    `json:"-"`
	Temperature      *int      `json:"-"`
	CPUPercent       *float64  `json:"cpu_percent"`
	CPUCount         int       `json:"cpu_count"`
	MemoryBytes      *uint64   `json:"memory_bytes"`
	MemoryTotalBytes uint64    `json:"memory_total_bytes"`
	MemoryPercent    *float64  `json:"memory_percent"`
	BatteryPercent   *int      `json:"battery_percent,omitempty"`
	SampledAt        time.Time `json:"sampled_at"`
}

type cpuSample struct{ total, idle uint64 }

// Inspector is owned by the service's sequential observation loop. Sampling
// never sleeps and is shared by all browser sessions, independently of Docker.
type Inspector struct {
	machineType  string
	machineModel string
	previous     cpuSample
	havePrevious bool
}

func (i *Inspector) batteryPercent(root string) *int {
	if i.machineType != "Luna" {
		return nil
	}
	gauges, _ := filepath.Glob(filepath.Join(root, "sys/class/power_supply/bq27546-*/capacity"))
	if len(gauges) != 1 {
		return nil
	}
	data, err := os.ReadFile(gauges[0])
	if err != nil {
		return nil
	}
	percent, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil || percent < 0 || percent > 100 {
		return nil
	}
	return &percent
}

func (i *Inspector) sample(root string) Resources {
	r := Resources{SampledAt: time.Now().UTC()}
	if b, err := os.ReadFile(filepath.Join(root, "stat")); err == nil {
		current, count, ok := parseCPU(string(b))
		r.CPUCount = count
		if ok {
			if i.havePrevious && current.total > i.previous.total && current.idle >= i.previous.idle {
				total, idle := current.total-i.previous.total, current.idle-i.previous.idle
				if idle <= total {
					value := float64(total-idle) / float64(total) * 100
					r.CPUPercent = &value
				}
			}
			i.previous, i.havePrevious = current, true
		} else {
			i.havePrevious = false
		}
	} else {
		i.havePrevious = false
	}
	if b, err := os.ReadFile(filepath.Join(root, "meminfo")); err == nil {
		total, available, ok := parseMemory(string(b))
		if ok {
			used := total - available
			percent := float64(used) / float64(total) * 100
			r.MemoryBytes = &used
			r.MemoryTotalBytes = total
			r.MemoryPercent = &percent
		}
	}
	return r
}

func parseCPU(content string) (cpuSample, int, bool) {
	var sample cpuSample
	count, valid := 0, false
	s := bufio.NewScanner(strings.NewReader(content))
	for s.Scan() {
		fields := strings.Fields(s.Text())
		if len(fields) == 0 {
			continue
		}
		if fields[0] == "cpu" {
			if len(fields) < 5 {
				return sample, count, false
			}
			// guest/guest_nice are already included in user/nice; omit them.
			for n := 1; n < len(fields) && n <= 8; n++ {
				value, err := strconv.ParseUint(fields[n], 10, 64)
				if err != nil || ^uint64(0)-sample.total < value {
					return sample, count, false
				}
				sample.total += value
				if n == 4 || n == 5 {
					sample.idle += value
				}
			}
			valid = true
		} else if strings.HasPrefix(fields[0], "cpu") {
			if _, err := strconv.ParseUint(strings.TrimPrefix(fields[0], "cpu"), 10, 32); err == nil {
				count++
			}
		}
	}
	return sample, count, valid && s.Err() == nil
}

func parseMemory(content string) (uint64, uint64, bool) {
	values := map[string]uint64{}
	for _, line := range strings.Split(content, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 || (fields[0] != "MemTotal:" && fields[0] != "MemAvailable:") {
			continue
		}
		if len(fields) != 3 || fields[2] != "kB" {
			return 0, 0, false
		}
		value, err := strconv.ParseUint(fields[1], 10, 64)
		if err != nil || value > ^uint64(0)/1024 {
			return 0, 0, false
		}
		values[fields[0]] = value * 1024
	}
	total := values["MemTotal:"]
	available, ok := values["MemAvailable:"]
	return total, available, ok && total > 0 && available <= total
}

// Do not infer a power failure from a missing or ambiguous sysfs reading.
func (i *Inspector) sampleSensors(root string, r *Resources) {
	if i.machineType == "Luna" {
		switch supplyReadings(root, "bq25890-charger-*", "online")["online"] {
		case "0":
			r.Power = "battery"
		case "1":
			r.Power = "mains"
		}
	}
	zones, _ := filepath.Glob(filepath.Join(root, "sys/class/thermal/thermal_zone*"))
	for _, zone := range zones {
		switch hardwareText(filepath.Join(zone, "type")) {
		case "cpu-thermal", "cpu_thermal", "soc-thermal", "soc_thermal", "x86_pkg_temp":
			milli, err := strconv.Atoi(hardwareText(filepath.Join(zone, "temp")))
			if err == nil && milli >= -40000 && milli <= 150000 {
				degrees := milli / 1000
				if r.Temperature == nil || degrees > *r.Temperature {
					r.Temperature = &degrees
				}
			}
		}
	}
}

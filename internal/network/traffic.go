package network

import (
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Five-minute idle observations need a little scheduling margin between samples.
const trafficLifetime = 6 * time.Minute

// Traffic is the observed transfer rate, distinct from negotiated link speeds.
// A nil Traffic means two usable counter samples are not yet available.
type Traffic struct {
	ReceiveBytesPerSecond  float64   `json:"receive_bytes_per_second"`
	TransmitBytesPerSecond float64   `json:"transmit_bytes_per_second"`
	SampledAt              time.Time `json:"sampled_at"`
	IntervalSeconds        float64   `json:"interval_seconds"`
}

type trafficSample struct {
	received, transmitted, index uint64
	at                           time.Time
	rate                         Traffic
	valid                        bool
}

// SampleTraffic performs one procfs read, without commands or active probes.
// It can refresh cached network observations without querying NetworkManager.
// Copy the interface slice: earlier reports may still be served concurrently.
func (m *Manager) SampleTraffic(report Report) Report {
	m.trafficMu.Lock()
	defer m.trafficMu.Unlock()
	return m.sampleTraffic(report, time.Now())
}

// sampleTraffic requires trafficMu; the explicit time also permits fixed samples
// in tests. Each successful sample replaces history, pruning disappeared devices.
func (m *Manager) sampleTraffic(report Report, now time.Time) Report {
	report.Interfaces = slices.Clone(report.Interfaces)
	wanted := make(map[string]bool, len(report.Interfaces))
	for _, i := range report.Interfaces {
		if i.Connected && interfacePattern.MatchString(i.Name) {
			wanted[i.Name] = true
		}
	}
	data, _ := os.ReadFile(m.path("/proc/net/dev"))
	counters := parseTraffic(string(data), wanted)
	next := make(map[string]trafficSample, len(counters))
	for n := range report.Interfaces {
		i := &report.Interfaces[n]
		i.Traffic = nil
		current, ok := counters[i.Name]
		if !ok {
			continue
		}
		index, err := strconv.ParseUint(m.read("/sys/class/net/"+i.Name+"/ifindex"), 10, 64)
		if err != nil || index == 0 {
			continue
		}
		current.index, current.at = index, now
		previous, found := m.traffic[i.Name]
		elapsed := now.Sub(previous.at)
		if found && previous.index == index && elapsed > 0 && elapsed <= trafficLifetime && current.received >= previous.received && current.transmitted >= previous.transmitted {
			if elapsed < time.Second {
				// A manual refresh must not replace the common sampling window
				// with a tiny interval (or turn an idle moment into a false zero).
				current = previous
			} else {
				current.rate = Traffic{
					ReceiveBytesPerSecond:  float64(current.received-previous.received) / elapsed.Seconds(),
					TransmitBytesPerSecond: float64(current.transmitted-previous.transmitted) / elapsed.Seconds(),
					SampledAt:              now.UTC(),
					IntervalSeconds:        elapsed.Seconds(),
				}
				current.valid = true
			}
		}
		next[i.Name] = current
		if current.valid {
			rate := current.rate
			i.Traffic = &rate
		}
	}
	m.traffic = next
	return report
}

func parseTraffic(data string, wanted map[string]bool) map[string]trafficSample {
	result := make(map[string]trafficSample, len(wanted))
	for line := range strings.Lines(data) {
		name, values, ok := strings.Cut(line, ":")
		name = strings.TrimSpace(name)
		if !ok || !wanted[name] {
			continue
		}
		fields := strings.Fields(values)
		if len(fields) != 16 {
			continue
		}
		received, rxErr := strconv.ParseUint(fields[0], 10, 64)
		transmitted, txErr := strconv.ParseUint(fields[8], 10, 64)
		if rxErr == nil && txErr == nil {
			result[name] = trafficSample{received: received, transmitted: transmitted}
		}
	}
	return result
}

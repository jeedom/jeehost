package network

import (
	"context"
	"math"
	"strconv"
	"strings"
)

// Link observation is read-only. Missing tools or driver metrics must not block
// network configuration, report a fabricated speed, or trigger an active scan.
func (m *Manager) linkMetrics(ctx context.Context, i Interface) Interface {
	if i.Hotspot {
		i.Signal, i.SignalDBM = nil, nil
		i.SpeedMbps, i.RxMbps = 0, 0
		return i
	}
	if !i.Connected {
		i.SSID = ""
		i.Signal = nil
		i.SignalDBM = nil
		i.SpeedMbps = 0
		i.RxMbps = 0
		return i
	}
	if !i.Wireless {
		speed, err := strconv.ParseFloat(m.read("/sys/class/net/"+i.Name+"/speed"), 64)
		if err == nil && validSpeed(speed) {
			i.SpeedMbps = speed
		}
		return i
	}
	output, err := m.Run(ctx, "iw", "dev", i.Name, "link")
	if err == nil {
		readWirelessLink(output, &i)
	}
	return i
}
func validSpeed(speed float64) bool {
	return speed > 0 && !math.IsNaN(speed) && !math.IsInf(speed, 0) && speed < 1e7
}
func bitrateMbps(value string) float64 {
	fields := strings.Fields(value)
	if len(fields) < 2 {
		return 0
	}
	valueNumber, err := strconv.ParseFloat(fields[0], 64)
	if err != nil {
		return 0
	}
	switch strings.ToLower(fields[1]) {
	case "gbit/s":
		valueNumber *= 1000
	case "mbit/s":
	case "kbit/s":
		valueNumber /= 1000
	default:
		return 0
	}
	if !validSpeed(valueNumber) {
		return 0
	}
	return valueNumber
}
func readWirelessLink(output string, i *Interface) {
	for _, line := range strings.Split(output, "\n") {
		key, value, ok := strings.Cut(strings.TrimSpace(line), ":")
		if !ok {
			continue
		}
		value = strings.TrimSpace(value)
		switch key {
		case "SSID":
			if i.SSID == "" {
				i.SSID = value
			}
		case "signal":
			fields := strings.Fields(value)
			if len(fields) != 2 || fields[1] != "dBm" {
				continue
			}
			v, err := strconv.ParseFloat(fields[0], 64)
			if err == nil && !math.IsNaN(v) && v >= -127 && v <= 0 {
				dbm := int(math.Round(v))
				i.SignalDBM = &dbm
			}
		case "tx bitrate":
			i.SpeedMbps = bitrateMbps(value)
		case "rx bitrate":
			i.RxMbps = bitrateMbps(value)
		}
	}
}

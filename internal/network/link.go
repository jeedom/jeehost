package network

import (
	"context"
	"math"
	"net/netip"
	"os"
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

// LocalUplink samples carrier and addresses without testing Internet or starting a Wi-Fi scan.
// PPP is a real cellular data link even when sysfs lists it as a virtual interface.
func (m *Manager) LocalUplink(ctx context.Context) (bool, error) {
	entries, err := os.ReadDir(m.path("/sys/class/net"))
	if err != nil {
		return false, err
	}
	var uncertain error
	for _, entry := range entries {
		name := entry.Name()
		base := "/sys/class/net/" + name + "/"
		if !m.supportedInterface(name) && m.read(base+"type") != "512" {
			continue
		} // ARPHRD_PPP
		if m.read(base+"carrier") != "1" && m.read(base+"operstate") != "up" {
			continue
		}
		addresses, err := m.Addresses(name)
		if err != nil {
			uncertain = err
			continue
		}
		for _, address := range addresses {
			prefix, err := netip.ParsePrefix(address)
			if err != nil || !usable(prefix.Addr()) {
				continue
			}
			if m.wireless(name) {
				// Only a station associated to an AP provides an upstream link.
				link, err := m.Run(ctx, "iw", "dev", name, "link")
				if err != nil {
					uncertain = err
					break
				}
				if !strings.HasPrefix(strings.TrimSpace(link), "Connected to ") {
					break
				}
			}
			return true, nil
		}
	}
	return false, uncertain
}

package host

import (
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/jeedom/jeehost/internal/luna"
)

// Hardware is read only when the user opens machine information. No subprocess,
// USB probing, disk scan or serial-device open is needed to inspect sysfs.
type Hardware struct {
	MachineType     string          `json:"machine_type"`
	Model           string          `json:"model,omitempty"`
	CPU             string          `json:"cpu,omitempty"`
	CPUCount        int             `json:"cpu_count"`
	FrequencyMHz    float64         `json:"frequency_mhz,omitempty"`
	MinFrequencyMHz float64         `json:"min_frequency_mhz,omitempty"`
	MaxFrequencyMHz float64         `json:"max_frequency_mhz,omitempty"`
	MemoryBytes     uint64          `json:"memory_bytes"`
	SwapBytes       uint64          `json:"swap_bytes"`
	Kernel          string          `json:"kernel,omitempty"`
	Architecture    string          `json:"architecture"`
	UptimeSeconds   float64         `json:"uptime_seconds"`
	Disks           []HardwareDisk  `json:"disks"`
	Radios          []HardwareRadio `json:"radios,omitempty"`
	USB             []USBDevice     `json:"usb"`
	Warnings        []string        `json:"warnings,omitempty"`
	CheckedAt       time.Time       `json:"checked_at"`
}
type HardwareDisk struct {
	Name      string `json:"name"`
	Model     string `json:"model,omitempty"`
	Bytes     uint64 `json:"bytes"`
	Removable bool   `json:"removable"`
}
type USBDevice struct {
	Port      string   `json:"port"`
	Bus       string   `json:"bus,omitempty"`
	Address   string   `json:"address,omitempty"`
	Name      string   `json:"name"`
	VendorID  string   `json:"vendor_id"`
	ProductID string   `json:"product_id"`
	SpeedMbps string   `json:"speed_mbps,omitempty"`
	Devices   []string `json:"devices,omitempty"`
}

// Limit kernel/firmware reads and remove NUL/control characters before display.
func hardwareText(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 1<<20))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if r == 0 {
			return ' '
		}
		if r < 32 && r != '\n' && r != '\t' {
			return -1
		}
		return r
	}, string(b)))
}
func hardwareNumber(path string) float64 {
	n, _ := strconv.ParseFloat(hardwareText(path), 64)
	if n < 0 {
		return 0
	}
	return n
}
func detectMachine(root string) (kind, model string) {
	path := func(p string) string { return filepath.Join(root, p) }
	deviceTree := func(name string) string {
		value := hardwareText(path("sys/firmware/devicetree/base/" + name))
		if value == "" {
			value = hardwareText(path("proc/device-tree/" + name))
		}
		return value
	}
	model = deviceTree("model")
	if model == "" {
		model = strings.TrimSpace(hardwareText(path("sys/class/dmi/id/sys_vendor")) + " " + hardwareText(path("sys/class/dmi/id/product_name")))
	}
	b := luna.DefaultButton()
	b.HandlerPath, b.ProfilePath = path(b.HandlerPath), path(b.ProfilePath)
	b.ModelPath, b.CompatiblePath = path(b.ModelPath), path(b.CompatiblePath)
	if b.IsLuna() {
		return "Luna", model
	}
	// Same firmware markers as Jeedom Core's getHardwareName. A generic Odroid
	// board alone is not enough to assert that a machine is a Jeedom Smart.
	for _, marker := range []struct{ path, name string }{
		{"media/boot/multiboot/meson64_odroidc2.dtb.linux", "Smart"},
		{"etc/update-motd.d/10-armbian-header-jeedomatlas", "Atlas"},
	} {
		if info, err := os.Stat(path(marker.path)); err == nil && info.Mode().IsRegular() {
			return marker.name, model
		}
	}
	name := strings.ToLower(model)
	switch {
	case name == "raspberry pi", strings.HasPrefix(name, "raspberry pi "):
		return "Raspberry Pi", model
	case strings.HasPrefix(name, "hardkernel odroid-"):
		return "Odroid", model
	}
	for _, compatible := range strings.Fields(deviceTree("compatible")) {
		switch {
		case strings.HasPrefix(compatible, "raspberrypi,"):
			return "Raspberry Pi", model
		case strings.HasPrefix(compatible, "hardkernel,odroid-"):
			return "Odroid", model
		}
	}
	return "DIY", model
}

func (c *Controller) Hardware() Hardware {
	path := func(p string) string { return filepath.Join(c.Root, p) }
	kind, model := detectMachine(c.Root)
	h := Hardware{MachineType: kind, Model: model, Architecture: runtime.GOARCH, CheckedAt: time.Now().UTC(), Disks: []HardwareDisk{}, USB: []USBDevice{}}
	h.Kernel = hardwareText(path("proc/sys/kernel/osrelease"))
	if fields := strings.Fields(hardwareText(path("proc/uptime"))); len(fields) > 0 {
		h.UptimeSeconds, _ = strconv.ParseFloat(fields[0], 64)
	}
	cpuinfo := hardwareText(path("proc/cpuinfo"))
	var mhzTotal float64
	var mhzCount int
	for _, line := range strings.Split(cpuinfo, "\n") {
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		key, value = strings.TrimSpace(key), strings.TrimSpace(value)
		switch key {
		case "processor":
			h.CPUCount++
		case "model name":
			if h.CPU == "" {
				h.CPU = value
			}
		case "Hardware":
			if h.CPU == "" {
				h.CPU = value
			}
		case "cpu MHz":
			if n, err := strconv.ParseFloat(value, 64); err == nil && n > 0 {
				mhzTotal += n
				mhzCount++
			}
		}
	}
	if h.CPU == "" {
		// Device Tree's last compatible value usually identifies the SoC on ARM.
		values := strings.Fields(hardwareText(path("sys/firmware/devicetree/base/compatible")))
		if len(values) > 0 {
			h.CPU = values[len(values)-1]
		}
	}
	if mhzCount > 0 {
		h.FrequencyMHz = mhzTotal / float64(mhzCount)
	}
	if h.CPUCount == 0 {
		h.Warnings = append(h.Warnings, "Informations processeur indisponibles.")
	}
	policies, _ := filepath.Glob(path("sys/devices/system/cpu/cpufreq/policy*"))
	if len(policies) == 0 {
		policies, _ = filepath.Glob(path("sys/devices/system/cpu/cpu[0-9]*/cpufreq"))
	}
	var current float64
	var currentCount int
	for _, policy := range policies {
		min := hardwareNumber(filepath.Join(policy, "cpuinfo_min_freq")) / 1000
		max := hardwareNumber(filepath.Join(policy, "cpuinfo_max_freq")) / 1000
		cur := hardwareNumber(filepath.Join(policy, "scaling_cur_freq")) / 1000
		if min > 0 && (h.MinFrequencyMHz == 0 || min < h.MinFrequencyMHz) {
			h.MinFrequencyMHz = min
		}
		if max > h.MaxFrequencyMHz {
			h.MaxFrequencyMHz = max
		}
		if cur > 0 {
			current += cur
			currentCount++
		}
	}
	if currentCount > 0 {
		h.FrequencyMHz = current / float64(currentCount)
	}
	for _, line := range strings.Split(hardwareText(path("proc/meminfo")), "\n") {
		fields := strings.Fields(line)
		if len(fields) != 3 || fields[2] != "kB" {
			continue
		}
		n, err := strconv.ParseUint(fields[1], 10, 64)
		if err != nil || n > ^uint64(0)/1024 {
			continue
		}
		if fields[0] == "MemTotal:" {
			h.MemoryBytes = n * 1024
		}
		if fields[0] == "SwapTotal:" {
			h.SwapBytes = n * 1024
		}
	}
	if h.MemoryBytes == 0 {
		h.Warnings = append(h.Warnings, "Informations mémoire indisponibles.")
	}
	disks, err := os.ReadDir(path("sys/block"))
	if err != nil {
		h.Warnings = append(h.Warnings, "Inventaire des disques indisponible.")
	}
	for _, entry := range disks {
		name := entry.Name()
		// Physical whole disks only; exclude RAM, optical, device-mapper and eMMC
		// hardware partitions, which would otherwise count the same storage twice.
		if !(strings.HasPrefix(name, "sd") || strings.HasPrefix(name, "hd") || strings.HasPrefix(name, "vd") || strings.HasPrefix(name, "xvd") || strings.HasPrefix(name, "nvme") || strings.HasPrefix(name, "mmcblk")) || strings.Contains(name, "boot") || strings.Contains(name, "rpmb") {
			continue
		}
		dir := path("sys/block/" + name)
		sectors, err := strconv.ParseUint(hardwareText(filepath.Join(dir, "size")), 10, 64)
		if err != nil || sectors == 0 || sectors > ^uint64(0)/512 {
			continue
		}
		h.Disks = append(h.Disks, HardwareDisk{Name: "/dev/" + name, Model: hardwareText(filepath.Join(dir, "device/model")), Bytes: sectors * 512, Removable: hardwareText(filepath.Join(dir, "removable")) == "1"})
	}
	usb, err := os.ReadDir(path("sys/bus/usb/devices"))
	if err != nil {
		h.Warnings = append(h.Warnings, "Inventaire USB indisponible.")
	}
	// tty and block class links resolve into their physical sysfs USB subtree.
	var nodes []struct{ resolved, name string }
	for _, class := range []string{"tty", "block", "hidraw", "net"} {
		entries, _ := os.ReadDir(path("sys/class/" + class))
		for _, entry := range entries {
			resolved, err := filepath.EvalSymlinks(path("sys/class/" + class + "/" + entry.Name()))
			if err != nil {
				continue
			}
			name := "/dev/" + entry.Name()
			if class == "net" {
				name = entry.Name()
			}
			nodes = append(nodes, struct{ resolved, name string }{resolved, name})
		}
	}
	for _, entry := range usb {
		port := entry.Name()
		if strings.HasPrefix(port, "usb") || strings.Contains(port, ":") {
			continue
		} // Root hubs and per-interface duplicates.
		dir := path("sys/bus/usb/devices/" + port)
		vendor, product := hardwareText(filepath.Join(dir, "idVendor")), hardwareText(filepath.Join(dir, "idProduct"))
		if vendor == "" || product == "" {
			continue
		}
		name := strings.TrimSpace(hardwareText(filepath.Join(dir, "manufacturer")) + " " + hardwareText(filepath.Join(dir, "product")))
		if name == "" {
			name = "Périphérique USB"
		}
		device := USBDevice{Port: port, Bus: hardwareText(filepath.Join(dir, "busnum")), Address: hardwareText(filepath.Join(dir, "devnum")), Name: name, VendorID: vendor, ProductID: product, SpeedMbps: hardwareText(filepath.Join(dir, "speed")), Devices: []string{}}
		if physical, err := filepath.EvalSymlinks(dir); err == nil {
			for _, node := range nodes {
				relative, err := filepath.Rel(physical, node.resolved)
				if err == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
					// Exclude devices on a child hub: list each node on its nearest USB device.
					nested := false
					for _, segment := range strings.Split(relative, string(filepath.Separator)) {
						if !strings.Contains(segment, ":") && strings.HasPrefix(segment, port+".") {
							nested = true
						}
					}
					if !nested {
						device.Devices = append(device.Devices, node.name)
					}
				}
			}
			if kind == "Luna" {
				if radio, ok := lunaUSBRadio(physical, device); ok {
					h.Radios = append(h.Radios, radio)
					device.Name = radio.Name + " · " + device.Name
				}
			}
		}
		h.USB = append(h.USB, device)
	}
	if kind == "Luna" {
		h.addLunaBoardRadios(c.Root)
	}
	return h
}

package host

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/jeedom/jeehost/internal/luna"
)

func hardwareFixture(t *testing.T, root, path, value string) {
	t.Helper()
	full := filepath.Join(root, path)
	if err := os.MkdirAll(filepath.Dir(full), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(value), 0644); err != nil {
		t.Fatal(err)
	}
}
func TestHardwareARMDisksAndUSBTopology(t *testing.T) {
	root := t.TempDir()
	for path, value := range map[string]string{
		"sys/firmware/devicetree/base/model":      "Rockchip RK3328 EVB\x00",
		"sys/firmware/devicetree/base/compatible": "rockchip,rk3328-evb\x00rockchip,rk3328\x00",
		"proc/cpuinfo": "processor : 0\nprocessor : 1\n",
		"proc/meminfo": "MemTotal: 2097152 kB\nSwapTotal: 1048576 kB\n",
		"proc/uptime":  "90061.2 4000\n", "proc/sys/kernel/osrelease": "6.12-fixture\n",
		"sys/devices/system/cpu/cpufreq/policy0/cpuinfo_min_freq": "408000",
		"sys/devices/system/cpu/cpufreq/policy0/cpuinfo_max_freq": "1512000",
		"sys/devices/system/cpu/cpufreq/policy0/scaling_cur_freq": "1200000",
		"sys/block/mmcblk0/size":                                  "62500000", "sys/block/mmcblk0/removable": "0",
		"sys/block/mmcblk0boot0/size": "8192", "sys/block/loop0/size": "8192",
		"sys/block/sda/size": "1953125000", "sys/block/sda/device/model": "USB SSD", "sys/block/sda/removable": "1",
		"sys/devices/usb1/1-2/idVendor": "1234", "sys/devices/usb1/1-2/idProduct": "5678",
		"sys/devices/usb1/1-2/product": "Hub", "sys/devices/usb1/1-2/busnum": "1",
		"sys/devices/usb1/1-2/1-2.3/idVendor": "10c4", "sys/devices/usb1/1-2/1-2.3/idProduct": "ea60",
		"sys/devices/usb1/1-2/1-2.3/manufacturer": "Silicon Labs", "sys/devices/usb1/1-2/1-2.3/product": "Radio Zigbee",
		"sys/devices/usb1/1-2/1-2.3/busnum": "1", "sys/devices/usb1/1-2/1-2.3/devnum": "4", "sys/devices/usb1/1-2/1-2.3/speed": "12",
	} {
		hardwareFixture(t, root, path, value)
	}
	for _, dir := range []string{"sys/bus/usb/devices", "sys/class/tty", "sys/devices/usb1/1-2/1-2.3/1-2.3:1.0/ttyUSB0"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0755); err != nil {
			t.Fatal(err)
		}
	}
	for path, target := range map[string]string{
		"sys/bus/usb/devices/1-2":       "../../../devices/usb1/1-2",
		"sys/bus/usb/devices/1-2.3":     "../../../devices/usb1/1-2/1-2.3",
		"sys/bus/usb/devices/1-2.3:1.0": "../../../devices/usb1/1-2/1-2.3/1-2.3:1.0",
		"sys/class/tty/ttyUSB0":         "../../devices/usb1/1-2/1-2.3/1-2.3:1.0/ttyUSB0",
	} {
		if err := os.Symlink(target, filepath.Join(root, path)); err != nil {
			t.Fatal(err)
		}
	}
	c := &Controller{Root: root}
	h := c.Hardware()
	if h.MachineType != "DIY" {
		t.Fatal("generic Rockchip board misidentified", h.MachineType)
	}
	if h.CPU != "rockchip,rk3328" || h.CPUCount != 2 || h.FrequencyMHz != 1200 || h.MinFrequencyMHz != 408 || h.MaxFrequencyMHz != 1512 {
		t.Fatal("ARM CPU", h)
	}
	if h.MemoryBytes != 2<<30 || h.SwapBytes != 1<<30 || h.UptimeSeconds != 90061.2 {
		t.Fatal("memory/uptime", h)
	}
	if len(h.Disks) != 2 || h.Disks[0].Name != "/dev/mmcblk0" || h.Disks[0].Bytes != 32000000000 || h.Disks[1].Bytes != 1000000000000 {
		t.Fatal("disk capacity/deduplication", h.Disks)
	}
	if len(h.USB) != 2 || len(h.USB[0].Devices) != 0 || h.USB[1].Port != "1-2.3" || h.USB[1].Name != "Silicon Labs Radio Zigbee" || len(h.USB[1].Devices) != 1 || h.USB[1].Devices[0] != "/dev/ttyUSB0" {
		t.Fatal("USB physical topology", h.USB)
	}
	if err := os.Remove(filepath.Join(root, "sys/bus/usb/devices/1-2.3")); err != nil {
		t.Fatal(err)
	}
	if got := c.Hardware(); len(got.USB) != 1 {
		t.Fatal("disconnected USB retained", got.USB)
	}
}

func TestMachineTypesUseFirmwareMarkers(t *testing.T) {
	for _, tc := range []struct{ marker, want string }{
		{"", "DIY"},
		{"media/boot/multiboot/meson64_odroidc2.dtb.linux", "Smart"},
		{"etc/update-motd.d/10-armbian-header-jeedomatlas", "Atlas"},
	} {
		t.Run(tc.want, func(t *testing.T) {
			root := t.TempDir()
			if tc.marker != "" {
				hardwareFixture(t, root, tc.marker, "")
			}
			if tc.want == "Smart" {
				hardwareFixture(t, root, "sys/firmware/devicetree/base/model", "Hardkernel ODROID-C2\x00")
			}
			if got, _ := detectMachine(root); got != tc.want {
				t.Fatal(got)
			}
		})
	}
	root := t.TempDir()
	// Same confirmed Luna identity used by physical recovery, with its real hook.
	hardwareFixture(t, root, "etc/jeehost/hardware", "luna")
	hardwareFixture(t, root, "etc/rc.button/battery_power_switch", "#!/bin/sh\nexit 0\n")
	handler := filepath.Join(root, "etc/rc.button/battery_power_switch")
	if err := os.Chmod(handler, 0755); err != nil {
		t.Fatal(err)
	}
	b := luna.DefaultButton()
	b.HandlerPath = handler
	b.ProfilePath = filepath.Join(root, "etc/jeehost/hardware")
	if err := b.Ensure(); err != nil {
		t.Fatal(err)
	}
	if got, _ := detectMachine(root); got != "Luna" {
		t.Fatal(got)
	}
}

func TestHardwareBoardIdentity(t *testing.T) {
	for _, tc := range []struct {
		name, kind, model string
		files             map[string]string
	}{
		{"Luna native", "Luna", "Jeedom Luna", map[string]string{
			"sys/firmware/devicetree/base/model":      "Jeedom Luna\x00",
			"sys/firmware/devicetree/base/compatible": "jeedom,luna\x00rockchip,rk3328\x00",
		}},
		{"Luna lookalike", "DIY", "", map[string]string{
			"sys/firmware/devicetree/base/compatible": "jeedom,luna-other\x00rockchip,rk3328\x00",
		}},
		{"Pi 5", "Raspberry Pi", "Raspberry Pi 5 Model B Rev 1.0", map[string]string{
			"sys/firmware/devicetree/base/model": "Raspberry Pi 5 Model B Rev 1.0\x00",
		}},
		{"Compute Module 4 via procfs", "Raspberry Pi", "Raspberry Pi Compute Module 4", map[string]string{
			"proc/device-tree/model": "Raspberry Pi Compute Module 4\x00",
		}},
		{"Pi via compatible", "Raspberry Pi", "", map[string]string{
			"proc/device-tree/compatible": "raspberrypi,4-model-b\x00brcm,bcm2711\x00",
		}},
		{"Odroid via model", "Odroid", "Hardkernel ODROID-C2", map[string]string{
			"sys/firmware/devicetree/base/model": "Hardkernel ODROID-C2\x00",
		}},
		{"Odroid via compatible", "Odroid", "", map[string]string{
			"sys/firmware/devicetree/base/compatible": "hardkernel,odroid-m1\x00rockchip,rk3568\x00",
		}},
		{"Odroid via DMI", "Odroid", "HARDKERNEL ODROID-H2", map[string]string{
			"sys/class/dmi/id/sys_vendor":   "HARDKERNEL\n",
			"sys/class/dmi/id/product_name": "ODROID-H2\n",
		}},
		{"SoC only", "DIY", "", map[string]string{
			"sys/firmware/devicetree/base/compatible": "rockchip,rk3568\x00",
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			for path, value := range tc.files {
				hardwareFixture(t, root, path, value)
			}
			got := (&Controller{Root: root}).Hardware()
			if got.MachineType != tc.kind || got.Model != tc.model {
				t.Fatalf("got type %q and model %q, want %q and %q", got.MachineType, got.Model, tc.kind, tc.model)
			}
		})
	}
}

func TestHardwareX86AndPartialInventory(t *testing.T) {
	root := t.TempDir()
	hardwareFixture(t, root, "proc/cpuinfo", "processor : 0\nmodel name : Intel fixture\ncpu MHz : 1000\nprocessor : 1\ncpu MHz : 2000\n")
	hardwareFixture(t, root, "sys/class/dmi/id/sys_vendor", "Vendor")
	hardwareFixture(t, root, "sys/class/dmi/id/product_name", "Mini PC")
	h := (&Controller{Root: root}).Hardware()
	if h.CPU != "Intel fixture" || h.CPUCount != 2 || h.FrequencyMHz != 1500 || h.Model != "Vendor Mini PC" || len(h.Warnings) != 3 {
		t.Fatal(h)
	}
	if h.Disks == nil || h.USB == nil {
		t.Fatal("missing inventories should be empty arrays")
	}
}

package host

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLunaRadioInventory(t *testing.T) {
	root := t.TempDir()
	link := func(name, target string) {
		t.Helper()
		p := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(root, target), p); err != nil {
			t.Fatal(err)
		}
	}
	usb := func(controller, port, tty string) {
		bus := port[:1]
		dir := "sys/devices/platform/" + controller + "/usb" + bus + "/" + bus + "-1/" + port
		hardwareFixture(t, root, dir+"/idVendor", "1a86")
		hardwareFixture(t, root, dir+"/idProduct", "7523")
		hardwareFixture(t, root, dir+"/product", "USB Serial")
		link("sys/bus/usb/devices/"+port, dir)
		node := dir + "/" + port + ":1.0/tty/" + tty
		hardwareFixture(t, root, node+"/dev", "188:0")
		link("sys/class/tty/"+tty, node)
	}
	usb("ff5c0000.usb", "7-1.2", "ttyUSB6")
	usb("ff5c0000.usb", "7-1.3", "ttyUSB4")
	usb("ff600000.usb", "8-1.3", "ttyUSB1")
	uart := "sys/devices/platform/ff120000.serial/serial0/tty/ttyS1"
	hardwareFixture(t, root, uart+"/dev", "4:65")
	link("sys/class/tty/ttyS1", uart)
	hardwareFixture(t, root, "sys/class/spidev/spidev0.0/dev", "153:0")
	c := Controller{Root: root}
	if h := c.Hardware(); len(h.Radios) != 0 || h.USB[0].Name != "USB Serial" {
		t.Fatal("other board", h)
	}
	hardwareFixture(t, root, "sys/firmware/devicetree/base/compatible", "jeedom,luna\x00rockchip,rk3328\x00")
	h := c.Hardware()
	if len(h.Radios) != 3 || h.Radios[0] != (HardwareRadio{Name: "Bluetooth LE", Device: "/dev/ttyUSB6"}) ||
		h.Radios[1] != (HardwareRadio{Name: "Zigbee", Device: "/dev/ttyUSB4"}) ||
		h.Radios[2] != (HardwareRadio{Name: "Port Z-Wave", Device: "/dev/ttyS1"}) {
		t.Fatal("Luna without LoRa", h.Radios)
	}
	if h.USB[1].Name != "Zigbee · USB Serial" || h.USB[2].Name != "USB Serial" {
		t.Fatal("USB names", h.USB)
	}
	config := "run/luna-lora/global_conf.json"
	hardwareFixture(t, root, config, `{/* "gateway_ID":"eeeeeeeeeeeeeeee" */ "gateway_conf":{"gateway_ID":"aabbccdd00112233","server_address":"x//y"}}`)
	h = c.Hardware()
	if len(h.Radios) != 4 || h.Radios[3] != (HardwareRadio{Name: "LoRa SX1302", Device: "/dev/spidev0.0", EUI: "AABBCCDD00112233"}) {
		t.Fatal("confirmed concentrator", h.Radios)
	}
	for _, id := range []string{"", "ffffffffffffffff", "0000000000000000", "@GATEWAY_EUI@", "abcdefghi2345678"} {
		hardwareFixture(t, root, config, `{"gateway_conf":{"gateway_ID":"`+id+`"}}`)
		if h := c.Hardware(); len(h.Radios) != 3 {
			t.Fatal("invalid EUI", id, h.Radios)
		}
	}
}

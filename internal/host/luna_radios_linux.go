package host

import (
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

type HardwareRadio struct {
	Name   string `json:"name"`
	Device string `json:"device"`
	EUI    string `json:"eui,omitempty"`
}

// Both internal USB bridges have the same VID/PID. Match the port on the
// Luna's RK3328 EHCI controller, independently of Linux's USB bus number.
func lunaUSBRadio(physical string, usb USBDevice) (HardwareRadio, bool) {
	bus, port, ok := strings.Cut(usb.Port, "-")
	if !ok || (port != "1.2" && port != "1.3") {
		return HardwareRadio{}, false
	}
	wiring := filepath.Join("ff5c0000.usb", "usb"+bus, bus+"-1", usb.Port)
	if !strings.HasSuffix(physical, "/"+wiring) {
		return HardwareRadio{}, false
	}
	for _, node := range usb.Devices {
		if strings.HasPrefix(node, "/dev/ttyUSB") || strings.HasPrefix(node, "/dev/ttyACM") {
			name := "Zigbee"
			if port == "1.2" {
				name = "Bluetooth LE"
			}
			return HardwareRadio{Name: name, Device: node}, true
		}
	}
	return HardwareRadio{}, false
}

// The packet forwarder accepts C and C++ comments. Preserve quoted strings
// (including URLs and escaped quotes) when removing comments for encoding/json.
var loraConfigTokens = regexp.MustCompile(`"(?:[^"\\]|\\.)*"|//[^\n]*|(?s:/\*.*?\*/)`)

func lunaGatewayEUI(root string) string {
	config := hardwareText(filepath.Join(root, "run/luna-lora/global_conf.json"))
	if config == "" {
		return ""
	}
	var gateway struct {
		Conf struct {
			ID string `json:"gateway_ID"`
		} `json:"gateway_conf"`
	}
	config = loraConfigTokens.ReplaceAllStringFunc(config, func(token string) string {
		if token[0] == '/' {
			return " "
		}
		return token
	})
	if json.Unmarshal([]byte(config), &gateway) != nil {
		return ""
	}
	eui := strings.ToUpper(gateway.Conf.ID)
	if len(eui) != 16 || eui == "0000000000000000" || eui == "FFFFFFFFFFFFFFFF" {
		return ""
	}
	if _, err := hex.DecodeString(eui); err != nil {
		return ""
	}
	return eui
}

func (h *Hardware) addLunaBoardRadios(root string) {
	tty, _ := filepath.EvalSymlinks(filepath.Join(root, "sys/class/tty/ttyS1"))
	if strings.Contains(tty, "/ff120000.serial/") {
		// The dedicated UART identifies the port; it does not prove the controller answered.
		h.Radios = append(h.Radios, HardwareRadio{Name: "Port Z-Wave", Device: "/dev/ttyS1"})
	}
	// A spidev node exists even on models without the concentrator. The relay
	// writes its runtime configuration only after receiving a valid hardware EUI.
	if _, err := os.Stat(filepath.Join(root, "sys/class/spidev/spidev0.0")); err == nil {
		if eui := lunaGatewayEUI(root); eui != "" {
			h.Radios = append(h.Radios, HardwareRadio{Name: "LoRa SX1302", Device: "/dev/spidev0.0", EUI: eui})
		}
	}
}

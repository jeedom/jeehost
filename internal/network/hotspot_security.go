package network

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

var supplicantVersionPattern = regexp.MustCompile(`^v([0-9]+)\.([0-9]+)(?:\.[0-9]+)?(?:[-+~][0-9A-Za-z._+~-]+)?$`)

// Older supplicants can announce SAE and start an AP while losing the password
// when preparing the AP configuration. The upstream AP-mode fix is in 2.10.
// This is a software prerequisite, not a guarantee about a radio's SAE/PMF.
func (m *Manager) hotspotWPA3(ctx context.Context) (bool, string) {
	raw, err := m.Run(ctx, "wpa_supplicant", "-v")
	if err != nil {
		return false, "WPA3 indisponible : version de wpa_supplicant indéterminée."
	}
	line, _, _ := strings.Cut(raw, "\n")
	fields := strings.Fields(line)
	if len(fields) != 2 || fields[0] != "wpa_supplicant" {
		return false, "WPA3 indisponible : version de wpa_supplicant indéterminée."
	}
	v := supplicantVersionPattern.FindStringSubmatch(fields[1])
	if v == nil {
		return false, "WPA3 indisponible : version de wpa_supplicant indéterminée."
	}
	major, e1 := strconv.Atoi(v[1])
	minor, e2 := strconv.Atoi(v[2])
	if e1 != nil || e2 != nil {
		return false, "WPA3 indisponible : version de wpa_supplicant indéterminée."
	}
	if major < 2 || major == 2 && minor < 10 {
		return false, fmt.Sprintf("WPA3 indisponible avec wpa_supplicant %s : le correctif SAE du mode hotspot nécessite la version 2.10 ou ultérieure.", strings.TrimPrefix(fields[1], "v"))
	}
	return true, ""
}

package network

import (
	"net/netip"
	"strings"
)

// Keep configured and observed addresses separate: a configured server need not
// be active, and automatic servers must not turn into manual settings on save.
func dnsAddresses(value string, ipv4Only bool) []string {
	result := []string{}
	seen := map[string]bool{}
	for _, part := range strings.FieldsFunc(value, func(r rune) bool { return r == ',' || r == ';' || r == ' ' || r == '\n' || r == '\t' || r == '\r' }) {
		ip, err := netip.ParseAddr(part)
		if err != nil || ipv4Only && !ip.Is4() || seen[ip.String()] {
			continue
		}
		seen[ip.String()] = true
		result = append(result, ip.String())
	}
	return result
}

func resolvconfServers(data string) []string {
	result := []string{}
	for _, line := range strings.Split(data, "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 2 && fields[0] == "nameserver" {
			result = append(result, dnsAddresses(fields[1], false)...)
		}
	}
	return result
}

package netprobe

import (
	"slices"
	"testing"
)

func TestBoundDNSServers(t *testing.T) {
	for _, tc := range []struct {
		name      string
		dual      bool
		dns, want []string
	}{
		{"primary IPv4", false, []string{"192.0.2.1", "2001:db8::1"}, []string{"192.0.2.1:53"}},
		{"IPv6 only", true, []string{"2001:db8::1"}, []string{"[2001:db8::1]:53"}},
		{"mixed", true, []string{"192.0.2.1", "2001:db8::1"}, []string{"192.0.2.1:53", "[2001:db8::1]:53"}},
		{"link-local", true, []string{"fe80::1", "fe80::2%wlan0", "fe80::3%ppp0"}, []string{"[fe80::1%ppp0]:53", "[fe80::3%ppp0]:53"}},
		{"no DNS on modem", true, []string{"", "--"}, []string{"1.1.1.1:53", "9.9.9.9:53", "[2606:4700:4700::1111]:53", "[2620:fe::fe]:53"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := dnsServers("ppp0", tc.dns, tc.dual); !slices.Equal(got, tc.want) {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}

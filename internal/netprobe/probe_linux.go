// Package netprobe checks Internet access on a specific Linux interface.
package netprobe

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/netip"
	"regexp"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
)

var interfacePattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,14}$`)

// Probe keeps the IPv4 contract of Ethernet and Wi-Fi priority checks.
func Probe(ctx context.Context, device string, dns []string) bool {
	return probe(ctx, device, dns, "tcp4")
}

// ProbeDualStack lets the dialer try both families on a mobile bearer.
// The DNS transport need not match the family of the HTTPS endpoint.
func ProbeDualStack(ctx context.Context, device string, dns []string) bool {
	return probe(ctx, device, dns, "tcp")
}

func dnsServers(device string, dns []string, dual bool) []string {
	var servers []string
	for _, s := range dns {
		ip, err := netip.ParseAddr(strings.TrimSpace(s))
		if err != nil || ip.IsUnspecified() || ip.IsLoopback() || ip.IsMulticast() {
			continue
		}
		ip = ip.Unmap()
		if ip.Is6() {
			if !dual || (ip.Zone() != "" && ip.Zone() != device) {
				continue
			}
			if ip.IsLinkLocalUnicast() {
				ip = ip.WithZone(device)
			}
		}
		servers = append(servers, net.JoinHostPort(ip.String(), "53"))
	}
	if len(servers) == 0 {
		servers = []string{"1.1.1.1:53", "9.9.9.9:53"}
		if dual {
			servers = append(servers, "[2606:4700:4700::1111]:53", "[2620:fe::fe]:53")
		}
	}
	return servers
}

// Bind both DNS and HTTP to the tested interface. Otherwise a successful test
// through the backup would falsely report the primary as recovered.
func probe(ctx context.Context, device string, dns []string, network string) bool {
	if !interfacePattern.MatchString(device) {
		return false
	}
	control := func(_, _ string, c syscall.RawConn) error {
		var err error
		if e := c.Control(func(fd uintptr) {
			err = syscall.SetsockoptString(int(fd), syscall.SOL_SOCKET, syscall.SO_BINDTODEVICE, device)
		}); e != nil {
			return e
		}
		return err
	}
	servers := dnsServers(device, dns, network == "tcp")
	var next atomic.Uint32
	resolver := &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, address string) (net.Conn, error) {
		var last error
		start := int(next.Add(1)-1) % len(servers)
		for i := range servers {
			server := servers[(start+i)%len(servers)]
			conn, err := (&net.Dialer{Timeout: time.Second, Control: control}).DialContext(ctx, network, server)
			if err == nil {
				return conn, nil
			}
			last = err
		}
		return nil, last
	}}
	dialer := &net.Dialer{Timeout: 3 * time.Second, Control: control, Resolver: resolver}
	transport := &http.Transport{Proxy: nil, DisableKeepAlives: true, DialContext: func(ctx context.Context, _ string, address string) (net.Conn, error) {
		return dialer.DialContext(ctx, network, address)
	}, TLSHandshakeTimeout: 3 * time.Second}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 4 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	for _, url := range []string{"https://cp.cloudflare.com/generate_204", "https://www.gstatic.com/generate_204"} {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		resp, err := client.Do(req)
		if err != nil {
			continue
		}
		_, readErr := io.Copy(io.Discard, io.LimitReader(resp.Body, 1024))
		resp.Body.Close()
		if readErr == nil && resp.StatusCode == http.StatusNoContent {
			return true
		}
	}
	return false
}

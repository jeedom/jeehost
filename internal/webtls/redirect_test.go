package webtls

import (
	"bufio"
	"crypto/tls"
	"crypto/x509"
	"io"
	"net"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func redirectTestServer(t *testing.T) (net.Listener, *http.Client, *atomic.Int32) {
	t.Helper()
	provider, err := Open(t.TempDir(), "", "", "redirect-test")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	listener := RedirectHTTP(raw, func(host string) bool {
		name, _, err := net.SplitHostPort(host)
		return err == nil && (name == "127.0.0.1" || name == "::1" || name == "localhost" || name == "jeehost.example")
	})
	calls := &atomic.Int32{}
	server := &http.Server{
		TLSConfig: provider.Config(), ReadHeaderTimeout: time.Second,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			if r.TLS == nil {
				t.Error("plaintext request reached the application")
			}
			w.WriteHeader(http.StatusUnauthorized)
		}),
	}
	done := make(chan error, 1)
	go func() { done <- server.ServeTLS(listener, "", "") }()
	authority := x509.NewCertPool()
	if !authority.AppendCertsFromPEM(provider.Public()) {
		t.Fatal("invalid test authority")
	}
	client := &http.Client{
		Timeout:   2 * time.Second,
		Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: authority, MinVersion: tls.VersionTLS12}, ForceAttemptHTTP2: true},
	}
	t.Cleanup(func() {
		client.CloseIdleConnections()
		_ = server.Close()
		_ = listener.Close()
		select {
		case err := <-done:
			if err != http.ErrServerClosed && err != net.ErrClosed {
				t.Error(err)
			}
		case <-time.After(time.Second):
			t.Error("HTTPS server did not stop")
		}
	})
	return listener, client, calls
}

func TestHTTPRedirectSharesPortWithAuthenticatedHTTPSAndHTTP2(t *testing.T) {
	listener, client, calls := redirectTestServer(t)
	address := listener.Addr().String()
	// An idle connection must not serialize all subsequent HTTP/TLS clients.
	silent, err := net.Dial("tcp", address)
	if err != nil {
		t.Fatal(err)
	}
	defer silent.Close()
	response, err := client.Get("http://" + address + "/api/v1/status?view=all")
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusUnauthorized || response.Request.URL.Scheme != "https" || response.Request.URL.Host != address || response.Request.URL.RequestURI() != "/api/v1/status?view=all" {
		t.Fatal("redirect changed the destination or bypassed authentication", response.Status, response.Request.URL)
	}
	if response.ProtoMajor != 2 {
		t.Fatal("HTTPS lost HTTP/2 negotiation", response.Proto)
	}
	if calls.Load() != 1 {
		t.Fatal("plaintext request reached the application", calls.Load())
	}
}

func TestPlaintextOnlyRedirectsSafeRequestsWithoutServingPrivateData(t *testing.T) {
	listener, _, calls := redirectTestServer(t)
	address := listener.Addr().String()
	cases := []struct {
		name, request, target string
	}{
		{"path and query", "GET /a%2Fb?x=a%2Fb HTTP/1.1\r\nHost: " + address + "\r\n\r\n", "https://" + address + "/a%2Fb?x=a%2Fb"},
		{"head and IPv6", "HEAD / HTTP/1.1\r\nHost: [::1]:81\r\n\r\n", "https://[::1]:81/"},
		{"configured DNS and port", "GET /? HTTP/1.1\r\nHost: jeehost.example:8181\r\n\r\n", "https://jeehost.example:8181/?"},
		{"forwarded host ignored", "GET / HTTP/1.1\r\nHost: " + address + "\r\nForwarded: host=attacker.example;proto=http\r\nX-Forwarded-Host: attacker.example\r\n\r\n", "https://" + address + "/"},
		{"network path stays local", "GET //attacker.example/path HTTP/1.1\r\nHost: " + address + "\r\n\r\n", "https://" + address + "//attacker.example/path"},
		{"foreign host", "GET / HTTP/1.1\r\nHost: attacker.example:81\r\n\r\n", ""},
		{"invalid port", "GET / HTTP/1.1\r\nHost: localhost:invalid\r\n\r\n", ""},
		{"userinfo in host", "GET / HTTP/1.1\r\nHost: localhost:81@attacker.example\r\n\r\n", ""},
		{"absolute URL", "GET http://attacker.example/ HTTP/1.1\r\nHost: " + address + "\r\n\r\n", ""},
		{"POST body not awaited or replayed", "POST /api/v1/auth/login HTTP/1.1\r\nHost: " + address + "\r\nContent-Length: 1000000\r\nExpect: 100-continue\r\n\r\n", ""},
		{"private POST rejected", "POST /api/v1/reset HTTP/1.1\r\nHost: " + address + "\r\nContent-Length: 0\r\n\r\n", ""},
		{"CONNECT rejected", "CONNECT localhost:81 HTTP/1.1\r\nHost: localhost:81\r\n\r\n", ""},
		{"malformed header", "GET / HTTP/1.1\r\ninvalid header\r\n\r\n", ""},
		{"bounded headers", "GET / HTTP/1.1\r\nHost: " + address + "\r\nX-Large: " + strings.Repeat("x", redirectHeaderLimit) + "\r\n\r\n", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			conn, err := net.DialTimeout("tcp", address, time.Second)
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			_ = conn.SetDeadline(time.Now().Add(time.Second))
			if _, err := io.WriteString(conn, tc.request); err != nil {
				t.Fatal(err)
			}
			response, err := http.ReadResponse(bufio.NewReader(conn), nil)
			if err != nil {
				t.Fatal(err)
			}
			defer response.Body.Close()
			status := http.StatusPermanentRedirect
			if tc.target == "" {
				status = http.StatusBadRequest
			}
			if response.StatusCode != status || response.Header.Get("Location") != tc.target {
				t.Fatal(response.Status, response.Header)
			}
			body, err := io.ReadAll(response.Body)
			if err != nil || len(body) != 0 || len(response.Cookies()) != 0 || response.Header.Get("Cache-Control") != "no-store" || !response.Close {
				t.Fatal("plaintext response exposed data or left the connection reusable", string(body), err, response.Header)
			}
		})
	}
	if calls.Load() != 0 {
		t.Fatal("plaintext reached the HTTPS application", calls.Load())
	}
}

func TestRedirectListenerShutdownClosesPendingClients(t *testing.T) {
	listener, _, _ := redirectTestServer(t)
	conn, err := net.Dial("tcp", listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := io.WriteString(conn, "G"); err != nil {
		t.Fatal(err)
	}
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(time.Second))
	if _, err := conn.Read(make([]byte, 1)); err == nil {
		t.Fatal("pending client survived listener shutdown")
	} else if e, ok := err.(net.Error); ok && e.Timeout() {
		t.Fatal("shutdown left the pending client blocked", err)
	}
}

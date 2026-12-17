package update

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// This helper is reached only by TestSystemdSelfUpdate in disposable CI guests.
// A local TLS API with a trusted CA exercises production URLs and credential
// loading in both real systemd services, without adding any updater test bypass.
func testSystemdWebUpdate(t *testing.T, ctx context.Context, dir, version string, archive, broken []byte, makeSource func(string, []byte) *fakeSource) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Jeehost disposable CI"},
		DNSNames: []string{"api.github.com"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	if err := os.WriteFile("/usr/local/share/ca-certificates/jeehost-ci.crt", certPEM, 0644); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.CommandContext(ctx, "update-ca-certificates").CombinedOutput(); err != nil {
		t.Fatalf("trust test CA: %v: %s", err, out)
	}
	hosts, err := os.ReadFile("/etc/hosts")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("/etc/hosts", append(hosts, []byte("\n127.0.0.1 api.github.com\n")...), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(TokenPath, []byte("jeehost-ci-private-read-token\n"), 0600); err != nil {
		t.Fatal(err)
	}
	var mu sync.RWMutex
	source := makeSource(version, archive)
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer jeehost-ci-private-read-token" {
			http.Error(w, "private repository", 401)
			return
		}
		mu.RLock()
		s := source
		mu.RUnlock()
		switch r.URL.Path {
		case "/repos/jeedom/jeehost/releases/latest":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(s.release)
		case "/repos/jeedom/jeehost/releases/assets/1":
			// Allow the API response/browser to disconnect before service restart.
			time.Sleep(time.Second)
			_, _ = w.Write(s.blobs[1])
		case "/repos/jeedom/jeehost/releases/assets/2":
			_, _ = w.Write(s.blobs[2])
		default:
			http.NotFound(w, r)
		}
	}))
	server.Listener.Close()
	server.Listener, err = net.Listen("tcp", "127.0.0.1:443")
	if err != nil {
		t.Fatal(err)
	}
	server.TLS = &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}}
	server.StartTLS()
	defer server.Close()
	if out, err := exec.CommandContext(ctx, filepath.Join(dir, "jeehost-old"), "install", "service").CombinedOutput(); err != nil {
		t.Fatalf("install web fixture: %v: %s", err, out)
	}
	client := &http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{Proxy: nil, DisableKeepAlives: true}}
	defer client.CloseIdleConnections()
	const base = "http://127.0.0.1:8181"
	request := func(method, path string, body any, dest any) error {
		var data []byte
		token := ""
		if method == http.MethodPost {
			r, err := client.Get(base + "/api/v1/session")
			if err != nil {
				return err
			}
			var session struct {
				Token string `json:"csrf_token"`
			}
			err = json.NewDecoder(r.Body).Decode(&session)
			r.Body.Close()
			if err != nil {
				return err
			}
			token = session.Token
			data, _ = json.Marshal(body)
		}
		r, _ := http.NewRequestWithContext(ctx, method, base+path, bytes.NewReader(data))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-Jeehost-CSRF", token)
		response, err := client.Do(r)
		if err != nil {
			return err
		}
		defer response.Body.Close()
		if response.StatusCode >= 300 {
			b, _ := io.ReadAll(response.Body)
			return fmt.Errorf("HTTP %d: %s", response.StatusCode, b)
		}
		if dest != nil {
			return json.NewDecoder(response.Body).Decode(dest)
		}
		return nil
	}
	type status struct {
		Version string    `json:"version"`
		Update  WebStatus `json:"self_update"`
	}
	wait := func(description string, predicate func(status) bool) status {
		t.Helper()
		deadline := time.Now().Add(40 * time.Second)
		var s status
		var err error
		for time.Now().Before(deadline) && ctx.Err() == nil {
			err = request("GET", "/api/v1/status", nil, &s)
			if err == nil && predicate(s) {
				return s
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Fatalf("%s: %+v, %v", description, s, err)
		return s
	}
	run := func(wantVersion, wantStatus string) {
		t.Helper()
		if err := request("POST", "/api/v1/update/check", struct{}{}, nil); err != nil {
			t.Fatal(err)
		}
		wait("release available", func(s status) bool { return s.Update.State == "available" && s.Update.Result.Latest == wantVersion })
		var receipt WorkerRequest
		if err := request("POST", "/api/v1/update", map[string]string{"version": wantVersion}, &receipt); err != nil {
			t.Fatal(err)
		}
		// No browser connection is retained while the independent worker restarts
		// jeehost.service and, for the broken candidate, restores the previous binary.
		client.CloseIdleConnections()
		s := wait("detached worker finished", func(s status) bool {
			return s.Version == version && s.Update.Worker != nil && s.Update.Worker.ID == receipt.ID && s.Update.Worker.Status == wantStatus
		})
		if wantStatus == "failed" && s.Update.Worker.Error == "" {
			t.Fatal("rollback failure not reported")
		}
		if disk, err := BinaryVersion(ctx, BinaryPath); err != nil || disk != version {
			t.Fatal("unexpected installed version", disk, err)
		}
	}
	run(version, "succeeded")
	// Let --collect remove the completed transient unit before the next launch.
	wait("worker unit stopped", func(status) bool { busy, err := (DetachedSystemd{}).Busy(ctx); return err == nil && !busy })
	mu.Lock()
	source = makeSource("99.0.0", broken)
	mu.Unlock()
	run("99.0.0", "failed")
}

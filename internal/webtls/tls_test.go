package webtls

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestPrivateIdentityPersistenceTrustAndClones(t *testing.T) {
	dir := t.TempDir()
	p, err := Open(dir, "", "", "machine-one")
	if err != nil {
		t.Fatal(err)
	}
	cert, _ := p.Certificate()
	public := p.Public()
	info := p.Info()
	if info.Custom || info.Fingerprint == "" {
		t.Fatal(info)
	}
	if bytes.Contains(public, []byte("PRIVATE KEY")) {
		t.Fatal("public certificate contains key")
	}
	file, _ := os.Stat(filepath.Join(dir, "identity.json"))
	if file.Mode().Perm() != 0600 {
		t.Fatal("key file permissions")
	}
	again, err := Open(dir, "", "", "machine-one")
	if err != nil {
		t.Fatal(err)
	}
	cert2, _ := again.Certificate()
	if !bytes.Equal(cert.Certificate[0], cert2.Certificate[0]) || again.Info().Fingerprint != info.Fingerprint {
		t.Fatal("restart changed certificate")
	}
	authority := x509.NewCertPool()
	if !authority.AppendCertsFromPEM(public) {
		t.Fatal("bad public CA")
	}
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) }))
	server.TLS = p.Config()
	server.TLS.Certificates = []tls.Certificate{*cert}
	server.StartTLS()
	defer server.Close()
	response, err := (&http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: authority, MinVersion: tls.VersionTLS12}}}).Get(server.URL)
	if err != nil {
		t.Fatal("certificate is not trusted after CA import", err)
	}
	response.Body.Close()
	clone, err := Open(dir, "", "", "machine-two")
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(clone.Public(), public) {
		t.Fatal("clone reused private identity")
	}
	read, err := ReadInfo(dir, "")
	if err != nil || read.Fingerprint != clone.Info().Fingerprint {
		t.Fatal("CLI fingerprint", read, err)
	}
}
func TestNetworkNamesRenewLeafAndKeepAuthority(t *testing.T) {
	p, err := Open(t.TempDir(), "", "", "box")
	if err != nil {
		t.Fatal(err)
	}
	authority := p.Public()
	old, _ := p.Certificate()
	p.names = func() []string { return []string{"127.0.0.1", "192.0.2.10", "newbox.local"} }
	next, err := p.Certificate()
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(old.Certificate[0], next.Certificate[0]) || !bytes.Equal(authority, p.Public()) {
		t.Fatal("network update did not preserve authority")
	}
	if next.Leaf.VerifyHostname("192.0.2.10") != nil || next.Leaf.VerifyHostname("newbox.local") != nil {
		t.Fatal("new addresses not covered")
	}
}
func TestCustomCertificateAndFailClosedOnCorruptIdentity(t *testing.T) {
	dir := t.TempDir()
	p, err := Open(dir, "", "", "box")
	if err != nil {
		t.Fatal(err)
	}
	cert, key := filepath.Join(dir, "custom.pem"), filepath.Join(dir, "custom.key")
	os.WriteFile(cert, p.data.Certificate, 0600)
	os.WriteFile(key, p.data.Key, 0600)
	custom, err := Open(dir, cert, key, "box")
	if err != nil || !custom.Info().Custom {
		t.Fatal(custom, err)
	}
	block, _ := pem.Decode(custom.Public())
	if block == nil || !bytes.Equal(block.Bytes, p.cert.Certificate[0]) {
		t.Fatal("custom certificate download")
	}
	if err := os.WriteFile(filepath.Join(dir, "identity.json"), []byte("broken"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(dir, "", "", "box"); err == nil {
		t.Fatal("corrupt identity silently replaced")
	}
	if _, err := Open(dir, cert, cert, "box"); err == nil {
		t.Fatal("mismatched private key accepted")
	}
}

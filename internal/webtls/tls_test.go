package webtls

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"net"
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
	cert, _ := p.certificate("")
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
	cert2, _ := again.certificate("")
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

type tlsTestConn struct {
	net.Conn
	ip net.IP
}

func (c tlsTestConn) LocalAddr() net.Addr { return &net.TCPAddr{IP: c.ip} }

func TestNetworkNamesRenewLeafOnlyWhenUsed(t *testing.T) {
	p, err := Open(t.TempDir(), "", "", "box")
	if err != nil {
		t.Fatal(err)
	}
	authority := p.Public()
	getCertificate := p.Config().GetCertificate
	byIP := func(ip string) *tls.ClientHelloInfo {
		return &tls.ClientHelloInfo{Conn: tlsTestConn{ip: net.ParseIP(ip)}}
	}
	old, err := getCertificate(byIP("127.0.0.1"))
	if err != nil {
		t.Fatal(err)
	}
	p.names = func() []string { return []string{"127.0.0.1", "localhost", "192.0.2.10", "fe80::1234"} }
	for _, hello := range []*tls.ClientHelloInfo{
		byIP("127.0.0.1"), {ServerName: "localhost"}, {ServerName: "unknown.test"},
	} {
		cert, err := getCertificate(hello)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(old.Certificate[0], cert.Certificate[0]) {
			t.Fatal("an unrelated address change replaced the certificate")
		}
	}
	next, err := getCertificate(byIP("192.0.2.10"))
	if err != nil {
		t.Fatal(err)
	}
	if err := next.Leaf.VerifyHostname("192.0.2.10"); err != nil {
		t.Fatal(err)
	}
	p.names = func() []string { return []string{"127.0.0.1", "localhost", "192.0.2.10", "newbox.local"} }
	next, err = getCertificate(&tls.ClientHelloInfo{ServerName: "NewBox.local"})
	if err != nil {
		t.Fatal(err)
	}
	if err := next.Leaf.VerifyHostname("newbox.local"); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(authority, p.Public()) {
		t.Fatal("network update did not preserve authority")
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

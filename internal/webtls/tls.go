// Package webtls provisions a private CA per machine and serves local HTTPS.
package webtls

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jeedom/jeehost/internal/atomicfile"
)

type Info struct {
	ServerFingerprint string    `json:"server_fingerprint"`
	Custom            bool      `json:"custom"`
	Fingerprint       string    `json:"fingerprint"`
	Expires           time.Time `json:"expires_at"`
	Names             []string  `json:"names"`
}
type bundle struct {
	Identity    string `json:"identity"`
	CA          []byte `json:"ca"`
	CAKey       []byte `json:"ca_key"`
	Certificate []byte `json:"certificate"`
	Key         []byte `json:"key"`
}
type Provider struct {
	mu                sync.Mutex
	path              string
	certPath, keyPath string
	data              bundle
	cert              tls.Certificate
	names             func() []string
	// Handshakes reuse the validated certificate until nextCheck. Names absent
	// from it are looked up against the host's addresses once per period.
	now       func() time.Time
	nextCheck time.Time
	misses    map[string]struct{}
}

// certificateCheckPeriod bounds how long a handshake reuses the validated
// certificate before decoding/verifying it again, and how long a new local
// address can wait before its name triggers a renewal.
const certificateCheckPeriod = time.Minute

// maxCertificateMisses bounds per-period address lookups for unknown SNI names.
const maxCertificateMisses = 64

func Open(dir, certPath, keyPath, identity string, additionalNames ...string) (*Provider, error) {
	p := &Provider{path: filepath.Join(dir, "identity.json"), certPath: certPath, keyPath: keyPath, names: func() []string {
		names := localNames()
		for _, name := range additionalNames {
			if name != "" {
				names = append(names, strings.ToLower(name))
			}
		}
		return names
	}}
	if certPath != "" {
		var err error
		p.cert, err = tls.LoadX509KeyPair(certPath, keyPath)
		if err != nil {
			return nil, err
		}
		if len(p.cert.Certificate) == 0 {
			return nil, errors.New("certificat HTTPS vide")
		}
		p.cert.Leaf, err = x509.ParseCertificate(p.cert.Certificate[0])
		if err != nil {
			return nil, err
		}
		if time.Now().Before(p.cert.Leaf.NotBefore) || !time.Now().Before(p.cert.Leaf.NotAfter) {
			return nil, errors.New("certificat HTTPS expiré ou pas encore valide")
		}
		return p, nil
	}
	err := atomicfile.ReadJSON(p.path, &p.data)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if errors.Is(err, os.ErrNotExist) || p.data.Identity != identity {
		p.data = bundle{Identity: identity}
		if err = p.makeCA(); err != nil {
			return nil, err
		}
	}
	if err = p.refresh(""); err != nil {
		return nil, err
	}
	return p, nil
}
func serial() (*big.Int, error) { return rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128)) }
func marshalKey(key *ecdsa.PrivateKey) ([]byte, error) {
	b, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, err
	}
	return pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: b}), nil
}
func (p *Provider) makeCA() error {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	number, err := serial()
	if err != nil {
		return err
	}
	ca := &x509.Certificate{SerialNumber: number, Subject: pkix.Name{CommonName: "Jeehost local CA " + number.Text(16)}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().AddDate(10, 0, 0), IsCA: true, BasicConstraintsValid: true, MaxPathLen: 0, MaxPathLenZero: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageCRLSign}
	der, err := x509.CreateCertificate(rand.Reader, ca, ca, &key.PublicKey, key)
	if err != nil {
		return err
	}
	p.data.CA = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	p.data.CAKey, err = marshalKey(key)
	return err
}
func localNames() []string {
	names := []string{"127.0.0.1", "::1", "localhost"}
	if name, err := os.Hostname(); err == nil && name != "" {
		name = strings.ToLower(name)
		names = append(names, name)
		short, _, _ := strings.Cut(name, ".")
		names = append(names, short, short+".local")
	}
	if addrs, err := net.InterfaceAddrs(); err == nil {
		for _, addr := range addrs {
			ip, _, e := net.ParseCIDR(addr.String())
			if e == nil && !ip.IsUnspecified() {
				names = append(names, ip.String())
			}
		}
	}
	slices.Sort(names)
	return slices.Compact(names)
}
func (p *Provider) refresh(name string) error {
	if p.certPath != "" {
		return nil
	}
	caBlock, _ := pem.Decode(p.data.CA)
	keyBlock, _ := pem.Decode(p.data.CAKey)
	if caBlock == nil || keyBlock == nil {
		return errors.New("identité HTTPS illisible ; fichiers conservés")
	}
	ca, err := x509.ParseCertificate(caBlock.Bytes)
	if err != nil {
		return err
	}
	keyAny, err := x509.ParsePKCS8PrivateKey(keyBlock.Bytes)
	if err != nil {
		return err
	}
	caKey, ok := keyAny.(*ecdsa.PrivateKey)
	if !ok {
		return errors.New("clé de l’autorité HTTPS invalide")
	}
	if !ca.IsCA || !bytes.Equal(ca.RawSubjectPublicKeyInfo, mustPublicKey(&caKey.PublicKey)) {
		return errors.New("clé et autorité HTTPS incompatibles")
	}
	if !time.Now().Before(ca.NotAfter.Add(-24 * time.Hour)) {
		return errors.New("autorité HTTPS expirée ; renouvellement explicite nécessaire")
	}
	existing, err := tls.X509KeyPair(p.data.Certificate, p.data.Key)
	valid := err == nil && len(existing.Certificate) > 0
	var names []string
	if valid {
		existing.Leaf, err = x509.ParseCertificate(existing.Certificate[0])
		valid = err == nil
		if valid {
			valid = time.Now().After(existing.Leaf.NotBefore) && time.Now().Add(14*24*time.Hour).Before(existing.Leaf.NotAfter) && existing.Leaf.CheckSignatureFrom(ca) == nil
		}
		// A new address elsewhere on the host (for example a Docker interface)
		// should not replace the certificate used by existing clients.
		if valid && name != "" && existing.Leaf.VerifyHostname(name) != nil {
			names = p.names()
			valid = !slices.Contains(names, name)
		}
	}
	if valid {
		p.cert = existing
		return nil
	}
	if names == nil {
		names = p.names()
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	number, err := serial()
	if err != nil {
		return err
	}
	leaf := &x509.Certificate{SerialNumber: number, Subject: pkix.Name{CommonName: "Jeehost"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(90 * 24 * time.Hour), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	for _, name := range names {
		if ip := net.ParseIP(name); ip != nil {
			leaf.IPAddresses = append(leaf.IPAddresses, ip)
		} else {
			leaf.DNSNames = append(leaf.DNSNames, name)
		}
	}
	der, err := x509.CreateCertificate(rand.Reader, leaf, ca, &key.PublicKey, caKey)
	if err != nil {
		return err
	}
	p.data.Certificate = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	p.data.Key, err = marshalKey(key)
	if err != nil {
		return err
	}
	if err = atomicfile.WriteJSON(p.path, p.data); err != nil {
		return err
	}
	p.cert, err = tls.X509KeyPair(p.data.Certificate, p.data.Key)
	if err != nil {
		return err
	}
	p.cert.Leaf, err = x509.ParseCertificate(der)
	return err
}
func mustPublicKey(key any) []byte { v, _ := x509.MarshalPKIXPublicKey(key); return v }
func (p *Provider) certificate(name string) (*tls.Certificate, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := time.Now()
	if p.now != nil {
		now = p.now()
	}
	cached := p.cert.Leaf != nil && now.Before(p.nextCheck)
	if cached && (name == "" || p.cert.Leaf.VerifyHostname(name) == nil) {
		c := p.cert
		return &c, nil
	}
	if cached {
		// Look up the host's names once per period for each unknown name; a
		// flood of random SNI values falls back to the current certificate.
		if _, seen := p.misses[name]; seen || len(p.misses) >= maxCertificateMisses {
			c := p.cert
			return &c, nil
		}
		if !slices.Contains(p.names(), name) {
			p.misses[name] = struct{}{}
			c := p.cert
			return &c, nil
		}
		// A new local address or hostname: renew now, as before caching.
	}
	if err := p.refresh(name); err != nil {
		return nil, err
	}
	p.nextCheck, p.misses = now.Add(certificateCheckPeriod), map[string]struct{}{}
	if name != "" && p.cert.Leaf.VerifyHostname(name) != nil {
		p.misses[name] = struct{}{}
	}
	c := p.cert
	return &c, nil
}
func (p *Provider) Config() *tls.Config {
	return &tls.Config{MinVersion: tls.VersionTLS12, GetCertificate: func(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
		name := strings.ToLower(strings.TrimSuffix(hello.ServerName, "."))
		if name == "" {
			// Browsers connecting by IP omit SNI. Use the accepted socket's IP.
			if addr, ok := hello.Conn.LocalAddr().(*net.TCPAddr); ok {
				name = addr.IP.String()
			}
		}
		return p.certificate(name)
	}}
}
func fingerprint(der []byte) string {
	hash := sha256.Sum256(der)
	return strings.ToUpper(hex.EncodeToString(hash[:]))
}
func (p *Provider) Info() Info {
	p.mu.Lock()
	defer p.mu.Unlock()
	cert := p.cert.Leaf
	result := Info{ServerFingerprint: fingerprint(cert.Raw), Custom: p.certPath != "", Expires: cert.NotAfter, Names: append([]string{}, cert.DNSNames...)}
	for _, ip := range cert.IPAddresses {
		result.Names = append(result.Names, ip.String())
	}
	der := cert.Raw
	if !result.Custom {
		if block, _ := pem.Decode(p.data.CA); block != nil {
			der = block.Bytes
		}
	}
	result.Fingerprint = fingerprint(der)
	return result
}
func (p *Provider) Public() []byte {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.certPath != "" {
		return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: p.cert.Certificate[0]})
	}
	return bytes.Clone(p.data.CA)
}

// The local watchdog pins the configured leaf, including for user certificates
// whose DNS name is not localhost. No certificate is accepted without this check.
func (p *Provider) ProbeConfig() *tls.Config {
	return &tls.Config{MinVersion: tls.VersionTLS12, InsecureSkipVerify: true, VerifyConnection: func(state tls.ConnectionState) error {
		cert, err := p.certificate("")
		if err != nil {
			return err
		}
		if len(state.PeerCertificates) == 0 || !bytes.Equal(state.PeerCertificates[0].Raw, cert.Certificate[0]) {
			return errors.New("certificat de contrôle Jeehost différent")
		}
		return nil
	}}
}

// ReadInfo is read-only so an SSH/console check cannot race initial provisioning.
func ReadInfo(dir, certificatePath string) (Info, error) {
	var root, leaf []byte
	custom := certificatePath != ""
	if custom {
		data, err := os.ReadFile(certificatePath)
		if err != nil {
			return Info{}, err
		}
		root = data
		leaf = data
	} else {
		var data bundle
		if err := atomicfile.ReadJSON(filepath.Join(dir, "identity.json"), &data); err != nil {
			return Info{}, err
		}
		root = data.CA
		leaf = data.Certificate
	}
	rootBlock, _ := pem.Decode(root)
	leafBlock, _ := pem.Decode(leaf)
	if rootBlock == nil || leafBlock == nil {
		return Info{}, errors.New("certificat HTTPS illisible")
	}
	cert, err := x509.ParseCertificate(leafBlock.Bytes)
	if err != nil {
		return Info{}, err
	}
	return Info{Custom: custom, Fingerprint: fingerprint(rootBlock.Bytes), ServerFingerprint: fingerprint(leafBlock.Bytes), Expires: cert.NotAfter, Names: cert.DNSNames}, nil
}

// Package sshkeys manages named public keys without persisting private keys.
package sshkeys

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unicode"

	"github.com/jeedom/jeego/internal/atomicfile"
	"github.com/jeedom/jeego/internal/lock"
	"golang.org/x/crypto/ssh"
)

const fileLimit = 256 << 10

type Key struct {
	Fingerprint string `json:"fingerprint"`
	Name        string `json:"name"`
	Type        string `json:"type"`
	Managed     bool   `json:"managed"`
}
type Manager struct {
	Home     string
	LockPath string
}

func (m *Manager) path() string { return filepath.Join(m.Home, ".ssh", "authorized_keys") }
func safe(path string, directory bool) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid != uint32(os.Geteuid()) || info.Mode().Perm()&0022 != 0 || (directory && !info.IsDir()) || (!directory && !info.Mode().IsRegular()) {
		return errors.New("Chemin SSH non sûr ; vérifiez son propriétaire et ses permissions")
	}
	return nil
}
func (m *Manager) read() ([]byte, error) {
	if err := safe(m.Home, true); err != nil {
		return nil, err
	}
	if err := safe(filepath.Dir(m.path()), true); errors.Is(err, os.ErrNotExist) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	if err := safe(m.path(), false); errors.Is(err, os.ErrNotExist) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	f, err := os.Open(m.path())
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, fileLimit+1))
	if err != nil {
		return nil, err
	}
	if len(data) > fileLimit {
		return nil, errors.New("Fichier authorized_keys trop volumineux")
	}
	return data, nil
}
func parseLine(line []byte) (ssh.PublicKey, Key, bool) {
	public, comment, _, _, err := ssh.ParseAuthorizedKey(line)
	if err != nil {
		return nil, Key{}, false
	}
	key := Key{Fingerprint: ssh.FingerprintSHA256(public), Name: comment, Type: public.Type()}
	if parts := strings.SplitN(comment, ":", 3); len(parts) == 3 && parts[0] == "jeego" && len(parts[1]) == 16 {
		if _, err := hex.DecodeString(parts[1]); err == nil {
			key.Managed = true
			key.Name = parts[2]
		}
	}
	return public, key, true
}
func (m *Manager) List() ([]Key, error) {
	l, err := lock.AcquireRead(m.LockPath)
	if err != nil {
		return nil, err
	}
	defer l.Close()
	data, err := m.read()
	if err != nil {
		return nil, err
	}
	keys := []Key{}
	for _, line := range bytes.Split(data, []byte{'\n'}) {
		if _, key, ok := parseLine(line); ok {
			keys = append(keys, key)
		}
	}
	return keys, nil
}
func validName(name string) bool {
	return strings.TrimSpace(name) == name && len(name) > 0 && len(name) <= 64 && !strings.ContainsFunc(name, unicode.IsControl)
}
func parseInput(input string) (ssh.PublicKey, error) {
	input = strings.TrimSpace(input)
	if len(input) > 16<<10 || strings.ContainsAny(input, "\r\n") {
		return nil, errors.New("Collez une seule clé publique OpenSSH")
	}
	public, _, options, rest, err := ssh.ParseAuthorizedKey([]byte(input))
	if err != nil || len(options) != 0 || len(bytes.TrimSpace(rest)) != 0 {
		return nil, errors.New("Clé publique invalide ; les clés privées et les options SSH ne sont pas acceptées")
	}
	switch public.Type() {
	case ssh.KeyAlgoED25519, ssh.KeyAlgoECDSA256, ssh.KeyAlgoECDSA384, ssh.KeyAlgoECDSA521, ssh.KeyAlgoSKED25519, ssh.KeyAlgoSKECDSA256:
	case ssh.KeyAlgoRSA:
		crypto, ok := public.(ssh.CryptoPublicKey)
		if !ok {
			return nil, errors.New("Clé RSA invalide")
		}
		rsaKey, ok := crypto.CryptoPublicKey().(*rsa.PublicKey)
		if !ok || rsaKey.N.BitLen() < 2048 {
			return nil, errors.New("Une clé RSA doit avoir au moins 2048 bits")
		}
	default:
		return nil, errors.New("Type de clé non pris en charge ; utilisez Ed25519, RSA ou ECDSA")
	}
	return public, nil
}
func (m *Manager) Add(name, input string) (Key, error) {
	if !validName(name) {
		return Key{}, errors.New("Donnez un nom de 1 à 64 caractères à la clé")
	}
	public, err := parseInput(input)
	if err != nil {
		return Key{}, err
	}
	return m.add(name, public)
}
func (m *Manager) add(name string, public ssh.PublicKey) (Key, error) {
	l, err := lock.Acquire(m.LockPath)
	if err != nil {
		return Key{}, err
	}
	defer l.Close()
	data, err := m.read()
	if err != nil {
		return Key{}, err
	}
	fingerprint := ssh.FingerprintSHA256(public)
	count := 0
	for _, line := range bytes.Split(data, []byte{'\n'}) {
		if _, key, ok := parseLine(line); ok {
			if key.Fingerprint == fingerprint {
				return Key{}, errors.New("Cette clé publique est déjà autorisée")
			}
			if key.Managed {
				count++
			}
		}
	}
	if count >= 64 {
		return Key{}, errors.New("Limite de 64 clés Jeego atteinte")
	}
	id := make([]byte, 8)
	if _, err = rand.Read(id); err != nil {
		return Key{}, err
	}
	line := bytes.TrimSpace(ssh.MarshalAuthorizedKey(public))
	line = append(line, []byte(" jeego:"+hex.EncodeToString(id)+":"+name+"\n")...)
	// Preserve existing comments, options, unsupported keys and blank lines.
	if len(data) > 0 && data[len(data)-1] != '\n' {
		data = append(data, '\n')
	}
	data = append(data, line...)
	if len(data) > fileLimit {
		return Key{}, errors.New("Fichier authorized_keys trop volumineux")
	}
	if err = os.MkdirAll(filepath.Dir(m.path()), 0700); err != nil {
		return Key{}, err
	}
	if err = safe(filepath.Dir(m.path()), true); err != nil {
		return Key{}, err
	}
	if err = atomicfile.Write(m.path(), data, 0600); err != nil {
		return Key{}, err
	}
	return Key{Fingerprint: fingerprint, Name: name, Type: public.Type(), Managed: true}, nil
}
func (m *Manager) Remove(fingerprint string) error {
	if !strings.HasPrefix(fingerprint, "SHA256:") || len(fingerprint) > 100 {
		return errors.New("Empreinte de clé invalide")
	}
	l, err := lock.Acquire(m.LockPath)
	if err != nil {
		return err
	}
	defer l.Close()
	data, err := m.read()
	if err != nil {
		return err
	}
	var output []byte
	found := false
	for _, line := range bytes.SplitAfter(data, []byte{'\n'}) {
		if _, key, ok := parseLine(line); ok && key.Fingerprint == fingerprint && key.Managed {
			found = true
			continue
		}
		output = append(output, line...)
	}
	if !found {
		return errors.New("Clé Jeego introuvable ; actualisez la liste")
	}
	return atomicfile.Write(m.path(), output, 0600)
}

// Generate returns the private key only to its caller. Only its public half is
// written to authorized_keys; no private temporary file or history is created.
func (m *Manager) Generate(name string, passphrase []byte) (Key, []byte, error) {
	if !validName(name) || (len(passphrase) > 0 && (len(passphrase) < 8 || len(passphrase) > 1024 || bytes.ContainsRune(passphrase, 0))) {
		return Key{}, nil, errors.New("Nom de clé invalide ou phrase secrète de moins de 8 caractères")
	}
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return Key{}, nil, err
	}
	defer clear(private)
	var block *pem.Block
	if len(passphrase) > 0 {
		block, err = ssh.MarshalPrivateKeyWithPassphrase(private, name, passphrase)
	} else {
		block, err = ssh.MarshalPrivateKey(private, name)
	}
	if err != nil {
		return Key{}, nil, err
	}
	defer clear(block.Bytes)
	public, err := ssh.NewPublicKey(private.Public())
	if err != nil {
		return Key{}, nil, err
	}
	key, err := m.add(name, public)
	if err != nil {
		return Key{}, nil, err
	}
	return key, pem.EncodeToMemory(block), nil
}

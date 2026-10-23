package sshkeys

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
)

func publicKey(t *testing.T) string {
	t.Helper()
	public, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	key, _ := ssh.NewPublicKey(public)
	return string(ssh.MarshalAuthorizedKey(key))
}
func manager(t *testing.T) *Manager {
	t.Helper()
	return &Manager{Home: t.TempDir(), LockPath: filepath.Join(t.TempDir(), "ssh.lock")}
}
func TestKeysPreserveExistingAccessAndOnlyRemoveManagedEntries(t *testing.T) {
	m := manager(t)
	os.Mkdir(filepath.Join(m.Home, ".ssh"), 0700)
	existing := "# administrator\nrestrict " + strings.TrimSpace(publicKey(t)) + " admin\n\nunknown-future-key-format\n"
	os.WriteFile(m.path(), []byte(existing), 0600)
	key, err := m.Add("Mon ordinateur", publicKey(t))
	if err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(m.path())
	if !strings.HasPrefix(string(data), existing) {
		t.Fatal("unmanaged content changed")
	}
	list, err := m.List()
	if err != nil || len(list) != 2 || list[0].Managed || !list[1].Managed || list[1].Name != key.Name {
		t.Fatal(list, err)
	}
	if err := m.Remove(list[0].Fingerprint); err == nil {
		t.Fatal("unmanaged key deleted")
	}
	if err := m.Remove(key.Fingerprint); err != nil {
		t.Fatal(err)
	}
	data, _ = os.ReadFile(m.path())
	if string(data) != existing {
		t.Fatal("removal changed unrelated content")
	}
	info, _ := os.Stat(m.path())
	if info.Mode().Perm() != 0600 {
		t.Fatal("public key file permissions")
	}
}
func TestGenerateDownloadsEncryptedPrivateKeyWithoutPersistingIt(t *testing.T) {
	m := manager(t)
	key, private, err := m.Generate("Portable", []byte("long-test-passphrase"))
	if err != nil {
		t.Fatal(err)
	}
	defer clear(private)
	if _, err := ssh.ParsePrivateKey(private); err == nil {
		t.Fatal("private key not encrypted")
	}
	signer, err := ssh.ParsePrivateKeyWithPassphrase(private, []byte("long-test-passphrase"))
	if err != nil {
		t.Fatal(err)
	}
	if ssh.FingerprintSHA256(signer.PublicKey()) != key.Fingerprint {
		t.Fatal("downloaded private key does not match installed public key")
	}
	if _, err := m.Add("Duplicate", string(ssh.MarshalAuthorizedKey(signer.PublicKey()))); err == nil {
		t.Fatal("duplicate key accepted")
	}
	data, _ := os.ReadFile(m.path())
	if bytes.Contains(data, []byte("PRIVATE KEY")) || bytes.Contains(data, []byte("long-test-passphrase")) {
		t.Fatal("private data persisted")
	}
	if err := filepath.Walk(m.Home, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if !info.IsDir() && path != m.path() {
			t.Fatal("unexpected persisted file", path)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	key2, plain, err := m.Generate("Sans phrase", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(plain)
	signer, err = ssh.ParsePrivateKey(plain)
	if err != nil || ssh.FingerprintSHA256(signer.PublicKey()) != key2.Fingerprint {
		t.Fatal("plain OpenSSH key invalid", err)
	}
}
func TestKeyInputRejectsPrivateKeysOptionsMultipleKeysAndSymlinks(t *testing.T) {
	m := manager(t)
	public := strings.TrimSpace(publicKey(t))
	for _, input := range []string{"-----BEGIN OPENSSH PRIVATE KEY-----", public + "\n" + public, "command=\"id\" " + public, "no-port-forwarding " + public, "ssh-ed25519 broken"} {
		if _, err := m.Add("bad", input); err == nil {
			t.Fatal("invalid input accepted")
		}
	}
	if _, err := m.Add("name\ninjection", public); err == nil {
		t.Fatal("comment injection accepted")
	}
	if _, _, err := m.Generate("name", []byte("short")); err == nil {
		t.Fatal("short passphrase accepted")
	}
	target := filepath.Join(t.TempDir(), "unrelated")
	os.WriteFile(target, []byte("preserve"), 0600)
	os.Mkdir(filepath.Join(m.Home, ".ssh"), 0700)
	os.Symlink(target, m.path())
	if _, err := m.Add("name", public); err == nil {
		t.Fatal("authorized_keys symlink followed")
	}
	data, _ := os.ReadFile(target)
	if string(data) != "preserve" {
		t.Fatal("unrelated target modified")
	}
}

func BenchmarkKeysList(b *testing.B) {
	m := &Manager{Home: b.TempDir(), LockPath: filepath.Join(b.TempDir(), "keys.lock")}
	var content []byte
	for i := 0; i < 64; i++ {
		public, _, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			b.Fatal(err)
		}
		key, _ := ssh.NewPublicKey(public)
		content = append(content, ssh.MarshalAuthorizedKey(key)...)
	}
	if err := os.Mkdir(filepath.Dir(m.path()), 0700); err != nil {
		b.Fatal(err)
	}
	if err := os.WriteFile(m.path(), content, 0600); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		keys, err := m.List()
		if err != nil || len(keys) != 64 {
			b.Fatal("cannot list fixture keys", err)
		}
	}
}

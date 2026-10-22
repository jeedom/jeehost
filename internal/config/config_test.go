package config

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCorruptConfigPreservedWithFallback(t *testing.T) {
	p := filepath.Join(t.TempDir(), "config.json")
	c := Default()
	c.Web.Port = 8181
	if err := Save(p+".last-good", c); err != nil {
		t.Fatal(err)
	}
	broken := []byte(`{"schema_version":1,"web":`)
	if err := os.WriteFile(p, broken, 0600); err != nil {
		t.Fatal(err)
	}
	l := Load(p)
	if l.Config != c || l.Observation || len(l.Warnings) == 0 {
		t.Fatalf("unexpected fallback: %+v", l)
	}
	got, _ := os.ReadFile(p)
	if string(got) != string(broken) {
		t.Fatal("corrupt input overwritten")
	}
	if err := os.WriteFile(p+".last-good", []byte("broken"), 0600); err != nil {
		t.Fatal(err)
	}
	l = Load(p)
	if !l.Observation || l.Config.Web.Address != "127.0.0.1" {
		t.Fatalf("not in local observation: %+v", l)
	}
}

func TestRejectInvalidConfiguration(t *testing.T) {
	for _, input := range []string{`{}`, `{"schema_version":2,"web":{"address":"0.0.0.0","port":81}}`, `{"schema_version":1,"web":{"address":"example.org","port":81}}`, `{"schema_version":1,"web":{"address":"0.0.0.0","port":0}}`, `{"schema_version":1,"web":{"address":"0.0.0.0","port":81},"typo":true}`, `{"schema_version":1,"web":{"address":"0.0.0.0","port":81}} {}`} {
		t.Run(input, func(t *testing.T) {
			p := filepath.Join(t.TempDir(), "config.json")
			if err := os.WriteFile(p, []byte(input), 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := Read(p); err == nil {
				t.Fatal("invalid configuration accepted")
			}
		})
	}
}

func TestPortConflictFallsBackBeforeSaving(t *testing.T) {
	busy, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	free, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	old := Default()
	old.Web.Address = "127.0.0.1"
	old.Web.Port = free.Addr().(*net.TCPAddr).Port
	free.Close()
	c := old
	c.Web.Port = busy.Addr().(*net.TCPAddr).Port
	p := filepath.Join(t.TempDir(), "config.json")
	if err := Save(p, c); err != nil {
		t.Fatal(err)
	}
	if err := Save(p+".last-good", old); err != nil {
		t.Fatal(err)
	}
	l, loaded, err := Listen(p, Load(p))
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if loaded.Config != old || !strings.Contains(strings.Join(loaded.Warnings, " "), "Retour") {
		t.Fatalf("unexpected: %+v", loaded)
	}
	got, _ := Read(p)
	if got != c {
		t.Fatal("requested config was overwritten")
	}
	if err := Save(p, Config{}); err == nil {
		t.Fatal("invalid save succeeded")
	}
	got, _ = Read(p)
	if got != c {
		t.Fatal("failed save changed config")
	}
}

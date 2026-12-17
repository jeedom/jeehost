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

func TestMachineAPIRequiresLocalDistinctListenerAndMigratesOldConfig(t *testing.T) {
	p := filepath.Join(t.TempDir(), "config.json")
	old := `{"schema_version":1,"web":{"address":"0.0.0.0","port":81}}`
	if err := os.WriteFile(p, []byte(old), 0600); err != nil {
		t.Fatal(err)
	}
	c, err := Read(p)
	if err != nil || c.API != Default().API || c.APIURL() != "http://127.0.0.1:82/api/v1" {
		t.Fatal("old config did not acquire API defaults", c, err)
	}
	for _, api := range []Web{{"0.0.0.0", 82}, {"192.168.1.1", 82}, {"127.0.0.1", 80}, {"127.0.0.1", 81}, {"127.0.0.1", 0}} {
		c.API = api
		if c.Validate() == nil {
			t.Fatal("unsafe API listener accepted", api)
		}
	}
	c.API = Web{"::1", 8282}
	if c.Validate() != nil || c.APIURL() != "http://[::1]:8282/api/v1" {
		t.Fatal("IPv6 loopback rejected")
	}
}

func TestLegacyWebPort82KeepsWorking(t *testing.T) {
	p := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(p, []byte(`{"schema_version":1,"web":{"address":"0.0.0.0","port":82}}`), 0600); err != nil {
		t.Fatal(err)
	}
	c, err := Read(p)
	if err != nil || c.Web.Port != 82 || c.API.Port != 83 {
		t.Fatal("API defaults broke existing web listener", c, err)
	}
}

func TestHTTPSUsesExistingWebPortAndValidatesCustomCertificate(t *testing.T) {
	c := Default()
	if c.HTTPSAddress() != "0.0.0.0:81" {
		t.Fatal(c.HTTPSAddress())
	}
	for _, tls := range []TLS{{Certificate: "/cert.pem"}, {Key: "/key.pem"}, {Certificate: "relative.pem", Key: "/key.pem"}, {Hostname: "*.example.com"}, {Hostname: "bad..example.com"}, {Hostname: "bad.example.com:81"}} {
		c.TLS = tls
		if c.Validate() == nil {
			t.Fatal("invalid HTTPS config", tls)
		}
	}
	c.TLS = TLS{Hostname: "jeehost.example.com", Certificate: "/cert.pem", Key: "/key.pem"}
	if c.Validate() != nil {
		t.Fatal("custom certificate rejected")
	}
}

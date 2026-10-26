package deploy

import (
	"context"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/jeedom/jeego/internal/docker"
)

func embeddedRemoteService(t *testing.T, id string) ServiceManifest {
	t.Helper()
	data, err := serviceFiles.ReadFile("services/" + id + ".json")
	if err != nil {
		t.Fatal(err)
	}
	d, err := decodeService(data)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestRemoteServicesDockerLifecycleAndPrivateParameters(t *testing.T) {
	for _, id := range []string{"zerotier", "cloudflared", "vscode", "frp-client"} {
		t.Run(id, func(t *testing.T) {
			m, e, _ := catalogFixture(t)
			d := embeddedRemoteService(t, id)
			values := map[string]string{"network-id": "0123456789abcdef"}
			if id == "cloudflared" {
				values = map[string]string{"token": "cloudflare-private-token"}
			}
			if id == "vscode" {
				values = map[string]string{"password": "vscode-private-password"}
			}
			if id == "frp-client" {
				values = map[string]string{"username": "dns-user", "password": "frp-private-password"}
			}
			if err := runCatalog(m, d, "install", ServiceRequest{}); err == nil {
				t.Fatal("missing required parameter accepted")
			}
			if e.creates != 0 {
				t.Fatal("created container before checking required values")
			}
			if err := runCatalog(m, d, "install", ServiceRequest{Parameters: values}); err != nil {
				t.Fatal(err)
			}
			c := e.members[serviceName(d, d.Containers[0])]
			switch id {
			case "zerotier":
				if c.HostConfig.NetworkMode != "host" || !slices.Equal(c.HostConfig.CapAdd, []string{"NET_ADMIN", "SYS_ADMIN"}) || len(c.HostConfig.Devices) != 1 || c.HostConfig.Devices[0].PathOnHost != "/dev/net/tun" || c.Config.Healthcheck == nil || !slices.Equal(c.Config.Healthcheck.Test, []string{"NONE"}) {
					t.Fatal("invalid ZeroTier specification", c.HostConfig)
				}
				for _, bad := range []string{"", "1234", "0123456789abcdef;id", "../0123456789abc", "zzzzzzzzzzzzzzzz"} {
					if err := ValidateServiceRequest(d, "configure", ServiceRequest{Parameters: map[string]string{"network-id": bad}}); err == nil {
						t.Fatalf("invalid network accepted: %q", bad)
					}
				}
			case "cloudflared":
				if c.HostConfig.NetworkMode != "host" || !slices.Contains(c.Config.Env, "TUNNEL_TOKEN=cloudflare-private-token") || slices.Contains(c.Config.Cmd, values["token"]) {
					t.Fatal("token must be passed by environment to the official tunnel client")
				}
			case "vscode":
				if c.Config.User != "0:0" || !slices.Contains(c.Config.Cmd, "/host") || c.HostConfig.Privileged {
					t.Fatal("editor must run as root with host workspace")
				}
				if !slices.ContainsFunc(c.Mounts, func(v docker.Mount) bool {
					return v.Type == "bind" && v.Source == "/" && v.Destination == "/host" && v.RW
				}) {
					t.Fatal("host filesystem not writable")
				}
			case "frp-client":
				if !strings.HasPrefix(c.Config.Image, "ghcr.io/jeedom/frp-client@sha256:") || c.Config.User != "10001:10001" || c.HostConfig.NetworkMode != "host" || c.HostConfig.RestartPolicy.Name != "no" || c.HostConfig.Privileged || len(c.HostConfig.CapAdd) != 0 || len(c.HostConfig.Devices) != 0 || len(c.HostConfig.PortBindings) != 0 {
					t.Fatal("FRP must use the pinned public image, host network and explicit reconnects without extra privileges")
				}
				for _, expected := range []string{"FRP_USERNAME=dns-user", "FRP_PASSWORD=frp-private-password", "FRP_RELAY=jeeprdfrp-01.eu.jeedom.link", "FRP_LOCAL_IP=127.0.0.1", "FRP_LOCAL_PORT=80", "FRP_CA_FILE=/etc/ssl/certs/ca-certificates.crt"} {
					if !slices.Contains(c.Config.Env, expected) {
						t.Fatal("FRP parameter missing from container environment")
					}
				}
				if slices.Contains(c.Config.Cmd, values["password"]) || !slices.ContainsFunc(c.Mounts, func(v docker.Mount) bool {
					return v.Type == "bind" && v.Source == "/etc/ssl/certs" && v.Destination == "/etc/ssl/certs" && !v.RW
				}) {
					t.Fatal("FRP secret in command or missing public certificate mount")
				}
			}
			for _, action := range []string{"configure", "recreate", "stop", "start", "restart", "update"} {
				if err := runCatalog(m, d, action, ServiceRequest{}); err != nil {
					t.Fatal(action, err)
				}
			}
			status := m.ServiceStatus(context.Background(), d)
			if status.Status != "running" {
				t.Fatal(status)
			}
			encoded, _ := json.Marshal(status)
			for _, p := range d.Parameters {
				if p.Type != "secret" {
					continue
				}
				secret := values[p.ID]
				if strings.Contains(string(encoded), secret) {
					t.Fatal("public service state leaks secret")
				}
				if _, ok := status.Parameters[p.ID]; ok {
					t.Fatal("secret returned as ordinary parameter")
				}
				state, err := m.loadServiceState(id)
				if err != nil || state.Current.Parameters[p.ID] != secret {
					t.Fatal("secret lost during lifecycle", err)
				}
				info, err := os.Stat(m.serviceStatePath(id))
				if err != nil || info.Mode().Perm() != 0600 {
					t.Fatal("private plan is not 0600", err)
				}
				if err := runCatalog(m, d, "configure", ServiceRequest{Parameters: map[string]string{p.ID: "new-private-secret"}}); err != nil {
					t.Fatal(err)
				}
				state, _ = m.loadServiceState(id)
				if state.Current.Parameters[p.ID] != "new-private-secret" {
					t.Fatal("secret rotation not applied")
				}
			}
		})
	}
}

func TestFRPRejectsInvalidConnectionParameters(t *testing.T) {
	d := embeddedRemoteService(t, "frp-client")
	for _, invalid := range []map[string]string{
		{"username": ""}, {"password": ""}, {"password": strings.Repeat("p", 513)},
		{"relay": "https://relay.example.test"}, {"relay": "relay.example.test:443"},
		{"relay": "localhost"}, {"local-port": "0"}, {"local-port": "65536"},
		{"ca-file": "/root/relay.key"}, {"ca-file": "/etc/ssl/certs/../private.key"},
	} {
		values := map[string]string{"username": "dns-user", "password": "frp-private-password"}
		for key, value := range invalid {
			values[key] = value
		}
		if _, err := d.Values(values); err == nil {
			t.Fatal("invalid FRP connection parameters accepted")
		}
	}
}

func TestServiceRestartPolicyDefaultsAndValidation(t *testing.T) {
	d := embeddedRemoteService(t, "cloudflared")
	values := map[string]string{"token": "private-token"}
	for _, policy := range []string{"", "no", "unless-stopped"} {
		d.Containers[0].RestartPolicy = policy
		if err := d.Validate(); err != nil {
			t.Fatal(err)
		}
		want := policy
		if want == "" {
			want = "unless-stopped"
		}
		if got := serviceSpec(d, d.Containers[0], "test", "image", "", values).HostConfig.RestartPolicy.Name; got != want {
			t.Fatalf("restart policy %q: got %q, want %q", policy, got, want)
		}
	}
	d.Containers[0].RestartPolicy = "arbitrary-policy"
	if err := d.Validate(); err == nil {
		t.Fatal("invalid restart policy accepted")
	}
}

func TestZeroTierRefusesChangedPermissions(t *testing.T) {
	for _, mutation := range []string{"capability", "device", "entrypoint", "healthcheck"} {
		t.Run(mutation, func(t *testing.T) {
			m, e, _ := catalogFixture(t)
			d := embeddedRemoteService(t, "zerotier")
			if err := runCatalog(m, d, "install", ServiceRequest{Parameters: map[string]string{"network-id": "0123456789abcdef"}}); err != nil {
				t.Fatal(err)
			}
			name := serviceName(d, d.Containers[0])
			c := e.members[name]
			switch mutation {
			case "capability":
				c.HostConfig.CapAdd = []string{"SYS_ADMIN"}
			case "device":
				c.HostConfig.Devices = nil
			case "entrypoint":
				c.Config.Entrypoint = []string{"bad"}
			case "healthcheck":
				c.Config.Healthcheck = nil
			}
			e.members[name] = c
			if err := runCatalog(m, d, "remove", ServiceRequest{}); err == nil {
				t.Fatal("modified container accepted")
			}
			if e.stops != 0 || e.removes != 0 {
				t.Fatal("modified container was touched")
			}
		})
	}
}

func TestInstalledLNSGainsWebMetadataWithoutSpecChange(t *testing.T) {
	m, _, _ := catalogFixture(t)
	d := embeddedRemoteService(t, "lns")
	for i := range d.Containers {
		d.Containers[i].Web = nil
	}
	if err := runCatalog(m, d, "install", ServiceRequest{}); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, s := range m.Services() {
		if s.ID == "lns" {
			for _, c := range s.Definition.Containers {
				if c.ID == "chirpstack" {
					found = c.Web != nil && c.Web.Port == 8080
				}
			}
		}
	}
	if !found {
		t.Fatal("existing LNS did not gain an interface link")
	}
	state, err := m.loadServiceState("lns")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range state.Current.Definition.Containers {
		if c.Web != nil {
			t.Fatal("observation modified the saved Docker definition")
		}
	}
}

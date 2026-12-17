package deploy

import (
	"context"
	"encoding/json"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/jeedom/jeehost/internal/docker"
)

func remoteServiceFixture(t *testing.T, id string) ServiceManifest {
	t.Helper()
	data, err := serviceFiles.ReadFile("services/" + id + ".json")
	if id == "frp-client" {
		data, err = os.ReadFile("testdata/core-frp-client.json")
	}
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
			d := remoteServiceFixture(t, id)
			values := map[string]string{"network-id": "0123456789abcdef"}
			if id == "cloudflared" {
				values = map[string]string{"token": "cloudflare-private-token"}
			}
			if id == "vscode" {
				values = map[string]string{"password": "vscode-private-password"}
			}
			if id == "frp-client" {
				d = registerFRPFixture(t, m)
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
				if !strings.HasPrefix(c.Config.Image, "ghcr.io/jeedom/frp-client@sha256:") || c.Config.User != "10001:10001" || c.HostConfig.NetworkMode != "host" || c.HostConfig.RestartPolicy.Name != "unless-stopped" || c.HostConfig.Privileged || len(c.HostConfig.CapAdd) != 0 || len(c.HostConfig.Devices) != 0 || len(c.HostConfig.PortBindings) != 0 {
					t.Fatal("FRP must restart after crashes and host reboot, preserving voluntary stops without extra privileges")
				}
				for _, expected := range []string{"FRP_USERNAME=dns-user", "FRP_PASSWORD=frp-private-password", "FRP_RELAY=jeeprdfrp-01.eu.jeedom.link", "FRP_LOCAL_IP=127.0.0.1", "FRP_LOCAL_PORT=80"} {
					if !slices.Contains(c.Config.Env, expected) {
						t.Fatal("FRP parameter missing from container environment")
					}
				}
				if slices.ContainsFunc(c.Config.Env, func(value string) bool { return strings.HasPrefix(value, "FRP_CA_FILE=") }) {
					t.Fatal("FRP must use the certificate default provided by the image")
				}
				if slices.Contains(c.Config.Cmd, values["password"]) || slices.ContainsFunc(c.Mounts, func(v docker.Mount) bool {
					return v.Type == "bind" && v.Destination == "/etc/ssl/certs"
				}) {
					t.Fatal("FRP must use the image certificate without mounting the host trust store")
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

func registerFRPFixture(t *testing.T, m *Manager) ServiceManifest {
	t.Helper()
	data, err := os.ReadFile("testdata/core-frp-client.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.RegisterCoreService("frp-client", data); err != nil {
		t.Fatal(err)
	}
	definition, err := m.loadServiceDefinition("frp-client")
	if err != nil {
		t.Fatal(err)
	}
	return definition
}

func TestFRPRejectsInvalidConnectionParameters(t *testing.T) {
	d := remoteServiceFixture(t, "frp-client")
	for _, invalid := range []map[string]string{
		{"username": ""}, {"password": ""}, {"password": strings.Repeat("p", 513)},
		{"relay": "https://relay.example.test"}, {"relay": "relay.example.test:443"},
		{"relay": "localhost"}, {"local-port": "0"}, {"local-port": "65536"},
		{"relay": "relay.example.test,"}, {"relay": ",relay.example.test"},
		{"relay": "relay.example.test,,backup.example.test"},
		{"relay": "relay.example.test,https://backup.example.test"},
		{"relay": strings.Repeat("relay.example.test,", 16) + "backup.example.test"},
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

func TestFRPAcceptsOrderedRelayLists(t *testing.T) {
	d := remoteServiceFixture(t, "frp-client")
	for _, relay := range []string{"relay.example.test", "relay.example.test,backup.example.test", "relay.example.test, backup.example.test"} {
		values, err := d.Values(map[string]string{"username": "dns-user", "password": "private-password", "relay": relay})
		if err != nil {
			t.Fatal(err)
		}
		spec := serviceSpec(d, d.Containers[0], "test", "image", "", values)
		if !slices.Contains(spec.Env, "FRP_RELAY="+relay) {
			t.Fatal("relay list was not passed intact to the client")
		}
	}
}

func TestInstalledFRPAcceptsMultipleRelaysWithoutReinstallation(t *testing.T) {
	m, e, _ := catalogFixture(t)
	d := remoteServiceFixture(t, "frp-client")
	for i := range d.Parameters {
		if d.Parameters[i].ID == "relay" {
			d.Parameters[i].Label = "Serveur relais FRP"
			d.Parameters[i].Pattern = `(?:[a-z0-9](?:[a-z0-9\-]{0,61}[a-z0-9])?\.)+[a-z0-9](?:[a-z0-9\-]{0,61}[a-z0-9])?`
		}
	}
	// A parameter upgrade must preserve the installed container specification.
	d.Containers[0].RestartPolicy = "on-failure"
	if err := runCatalog(m, d, "install", ServiceRequest{Parameters: map[string]string{"username": "dns-user", "password": "private-password"}}); err != nil {
		t.Fatal(err)
	}
	registerFRPFixture(t, m)
	before, err := os.ReadFile(m.serviceStatePath(d.ID))
	if err != nil {
		t.Fatal(err)
	}
	creates, stops := e.creates, e.stops
	var selected ServiceDefinition
	for _, service := range m.Services() {
		if service.ID == d.ID {
			selected = service
		}
	}
	relays := "jeeprdfrp-01.eu.jeedom.link,jeeprdfrp-02.eu.jeedom.link"
	request := ServiceRequest{Confirm: true, Parameters: map[string]string{"relay": relays}}
	work, err := PrepareServiceWork(selected, "configure", request)
	if err != nil {
		t.Fatal("installed service still rejects the relay list", err)
	}
	for _, parameter := range selected.Definition.Parameters {
		if parameter.ID == "relay" && parameter.Label == "Serveur relais FRP" {
			t.Fatal("installed form still displays the obsolete single-relay label")
		}
	}
	after, err := os.ReadFile(m.serviceStatePath(d.ID))
	if err != nil || string(before) != string(after) || e.creates != creates || e.stops != stops {
		t.Fatal("reading the current parameter schema modified the deployment", err)
	}
	if _, err := m.Tasks.Run(context.Background(), "frp-client-configure", work); err != nil {
		t.Fatal("configuration failed after the request was accepted", err)
	}
	s, err := m.loadServiceState(d.ID)
	if err != nil || s.Current.Parameters["relay"] != relays || s.Current.Parameters["password"] != "private-password" || s.Current.Parameters["username"] != "dns-user" {
		t.Fatal("relay list or credentials lost", err)
	}
	c := e.members[serviceName(d, d.Containers[0])]
	if !slices.Contains(c.Config.Env, "FRP_RELAY="+relays) || c.HostConfig.RestartPolicy.Name != "on-failure" || c.Config.User != d.Containers[0].User {
		t.Fatal("parameter upgrade changed the saved specification or failed to set the relay list")
	}
	// The adopted validation must remain usable for subsequent lifecycle actions.
	if err := runCatalog(m, s.Current.Definition, "restart", ServiceRequest{}); err != nil {
		t.Fatal(err)
	}
}

func TestAllBuiltinServicesUseAutomaticRestartPolicy(t *testing.T) {
	definitions, err := loadServiceManifests("")
	if err != nil {
		t.Fatal(err)
	}
	for _, definition := range definitions {
		for _, container := range definition.Containers {
			if container.RestartPolicy != "" && container.RestartPolicy != "unless-stopped" {
				t.Fatalf("%s/%s does not restart after host reboot: %q", definition.ID, container.ID, container.RestartPolicy)
			}
		}
	}
}

func TestServiceRestartPolicyDefaultsAndValidation(t *testing.T) {
	d := remoteServiceFixture(t, "cloudflared")
	values := map[string]string{"token": "private-token"}
	for _, policy := range []string{"", "no", "on-failure", "unless-stopped"} {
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

func TestInstalledFRPHidesCAPathWithoutChangingItsSavedDeployment(t *testing.T) {
	m, e, _ := catalogFixture(t)
	d := remoteServiceFixture(t, "frp-client")
	d.SetupHint = "Ancienne indication de copie du certificat."
	d.Containers[0].RestartPolicy = "no"
	for i := range d.Parameters {
		d.Parameters[i].Hidden = false
	}
	d.Containers[0].Mounts = append(d.Containers[0].Mounts, ServiceMount{Type: "bind", Source: "/etc/ssl/certs", Target: "/etc/ssl/certs", ReadOnly: true})
	if err := runCatalog(m, d, "install", ServiceRequest{Parameters: map[string]string{"username": "dns-user", "password": "private-password"}}); err != nil {
		t.Fatal(err)
	}
	registerFRPFixture(t, m)
	before, err := os.ReadFile(m.serviceStatePath(d.ID))
	if err != nil {
		t.Fatal(err)
	}
	creates, stops := e.creates, e.stops
	found := false
	for _, service := range m.Services() {
		if service.ID != d.ID {
			continue
		}
		if strings.Contains(service.Definition.SetupHint, "Ancienne indication") {
			t.Fatal("old certificate instructions are still shown")
		}
		for _, parameter := range service.Definition.Parameters {
			if parameter.ID == "ca-file" {
				found = parameter.Hidden
			}
		}
	}
	if !found {
		t.Fatal("installed FRP CA path was not hidden")
	}
	after, err := os.ReadFile(m.serviceStatePath(d.ID))
	if err != nil || string(before) != string(after) || creates != e.creates || stops != e.stops {
		t.Fatal("reading presentation metadata changed the existing deployment", err)
	}
	if err := runCatalog(m, d, "restart", ServiceRequest{}); err != nil {
		t.Fatal("the saved deployment remains manageable", err)
	}
}

func TestHiddenServiceParameterRequiresUsableDefault(t *testing.T) {
	d := remoteServiceFixture(t, "cloudflared")
	d.Parameters[0].Hidden = true
	if err := d.Validate(); err == nil {
		t.Fatal("required secret hidden without a usable default")
	}
}

func TestInstalledFRPCanResetHiddenCAWithoutLosingCredentials(t *testing.T) {
	m, e, _ := catalogFixture(t)
	d := remoteServiceFixture(t, "frp-client")
	// Reproduce the manifest and custom CA path saved before the image
	// included its own certificate. Merely hiding the field must not rewrite it.
	d.Containers[0].Environment["FRP_CA_FILE"] = "{{ca-file}}"
	d.Containers[0].Mounts = append(d.Containers[0].Mounts, ServiceMount{Type: "bind", Source: "/etc/ssl/certs", Target: "/etc/ssl/certs", ReadOnly: true})
	if err := runCatalog(m, d, "install", ServiceRequest{Parameters: map[string]string{
		"username": "dns-user", "password": "private-password", "ca-file": "/etc/ssl/certs/relay.crt",
	}}); err != nil {
		t.Fatal(err)
	}
	registerFRPFixture(t, m)
	name := serviceName(d, d.Containers[0])
	previous := e.members[name]
	var selected ServiceDefinition
	for _, service := range m.Services() {
		if service.ID == d.ID {
			selected = service
		}
	}
	work, err := PrepareServiceWork(selected, "configure", ServiceRequest{Confirm: true, Parameters: map[string]string{
		"ca-file": "/etc/ssl/certs/ca-certificates.crt",
	}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = m.Tasks.Run(context.Background(), "frp-client-configure", work); err != nil {
		t.Fatal(err)
	}
	current := e.members[name]
	if current.ID == previous.ID || current.Image != previous.Image || !slices.Contains(current.Config.Env, "FRP_CA_FILE=/etc/ssl/certs/ca-certificates.crt") || slices.Contains(current.Config.Env, "FRP_CA_FILE=/etc/ssl/certs/relay.crt") {
		t.Fatal("explicit correction must replace the container with the same image and corrected CA")
	}
	s, err := m.loadServiceState(d.ID)
	if err != nil || s.Current.Parameters["password"] != "private-password" || s.Current.Parameters["username"] != "dns-user" {
		t.Fatal("CA correction lost stored credentials", err)
	}
	work, err = PrepareServiceWork(selected, "configure", ServiceRequest{Confirm: true, ApplyDefinition: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = m.Tasks.Run(t.Context(), "frp-client-apply-core-definition", work); err != nil {
		t.Fatal(err)
	}
	adopted, err := m.loadServiceState(d.ID)
	if err != nil || adopted.ID != s.ID || adopted.Current.Definition.Owner != coreServiceOwner || adopted.Current.Parameters["password"] != "private-password" {
		t.Fatal("Core did not take over the existing FRP service", err)
	}
	if c := e.members[name]; slices.ContainsFunc(c.Config.Env, func(value string) bool { return strings.HasPrefix(value, "FRP_CA_FILE=") }) {
		t.Fatal("Core manifest still overrides the CA bundled in the image")
	}
}

func TestZeroTierAcceptsChangedPermissionsAndRecreateRestoresThem(t *testing.T) {
	for _, mutation := range []string{"capability", "device", "entrypoint", "healthcheck"} {
		t.Run(mutation, func(t *testing.T) {
			m, e, _ := catalogFixture(t)
			d := remoteServiceFixture(t, "zerotier")
			if err := runCatalog(m, d, "install", ServiceRequest{Parameters: map[string]string{"network-id": "0123456789abcdef"}}); err != nil {
				t.Fatal(err)
			}
			name := serviceName(d, d.Containers[0])
			original := e.members[name]
			c := original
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
			// Ces réglages ne prouvent pas la propriété : ils ne bloquent plus
			// les actions, et une recréation reprend la description enregistrée.
			if err := runCatalog(m, d, "recreate", ServiceRequest{Confirm: true}); err != nil {
				t.Fatal("drift blocked recreate", err)
			}
			got := e.members[name]
			if got.ID == original.ID || !slices.Equal(got.HostConfig.CapAdd, original.HostConfig.CapAdd) || !reflect.DeepEqual(got.HostConfig.Devices, original.HostConfig.Devices) || !slices.Equal(got.Config.Entrypoint, original.Config.Entrypoint) || !reflect.DeepEqual(got.Config.Healthcheck, original.Config.Healthcheck) {
				t.Fatal("recreate did not restore the stored specification", got)
			}
		})
	}
}

func TestInstalledLNSGainsWebMetadataWithoutSpecChange(t *testing.T) {
	m, _, _ := catalogFixture(t)
	d, err := decodeService(serviceFixture(t, "lns"))
	if err != nil {
		t.Fatal(err)
	}
	for i := range d.Containers {
		d.Containers[i].Web = nil
	}
	if err := runCatalog(m, d, "install", ServiceRequest{}); err != nil {
		t.Fatal(err)
	}
	registerServiceFixture(t, m, "lns", "lns")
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

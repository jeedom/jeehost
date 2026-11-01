package docker

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
)

func TestContainerDetailsReadsAppliedConfigurationWithoutCredentials(t *testing.T) {
	id := strings.Repeat("a", 64)
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != "/containers/"+id+"/json" {
			t.Fatal(r.Method, r.URL)
		}
		_, _ = w.Write([]byte(`{"Id":"` + id + `","Name":"/jeedom","Image":"sha256:abc","Config":{"Image":"core:latest","User":"1000:1000","Env":["PASSWORD=private-secret"],"Cmd":["private-secret"],"Entrypoint":["private-secret"],"Labels":{"token":"private-secret"},"Healthcheck":{"Test":["private-secret"]}},"HostConfig":{"Privileged":true,"ReadonlyRootfs":true,"CapAdd":["NET_ADMIN"],"CapDrop":["ALL"],"NetworkMode":"host","Devices":[{"PathOnHost":"/dev/net/tun","PathInContainer":"/dev/net/tun","CgroupPermissions":"rwm"}],"Memory":536870912,"PidsLimit":128,"LogConfig":{"Type":"json-file","Config":{"token":"private-secret"}},"RestartPolicy":{"Name":"unless-stopped"}},"Mounts":[{"Type":"bind","Source":"/etc/service.conf","Destination":"/app/config","RW":false},{"Type":"volume","Name":"data","Source":"/var/lib/docker/volumes/data/_data","Destination":"/data","RW":true}],"NetworkSettings":{"Networks":{"bridge":{"IPAddress":"172.17.0.2","DriverOpts":{"token":"private-secret"}}}},"State":{"Status":"exited","Health":{"Status":"unhealthy","Log":[{"Output":"private-secret"}]},"Error":"private-secret"}}`))
	})
	d, err := c.ContainerDetails(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	if d.Config.User != "1000:1000" || !d.HostConfig.Privileged || !d.HostConfig.ReadonlyRootfs || d.HostConfig.NetworkMode != "host" || d.HostConfig.CapAdd[0] != "NET_ADMIN" || d.HostConfig.Devices[0].CgroupPermissions != "rwm" || d.HostConfig.Memory != 536870912 || *d.HostConfig.PidsLimit != 128 || d.State.Status != "exited" || len(d.Mounts) != 2 || d.Mounts[0].RW || !d.Mounts[1].RW || d.NetworkSettings.Networks["bridge"].IPAddress != "172.17.0.2" {
		t.Fatal("configuration Docker appliquée perdue")
	}
	b, err := json.Marshal(d)
	if err != nil || strings.Contains(string(b), "private-secret") || strings.Contains(string(b), `"Labels"`) || strings.Contains(string(b), `"Cmd"`) {
		t.Fatal("configuration privée exposée")
	}
	if len(d.Config.Env) != 1 || d.Config.Env[0].Name != "PASSWORD" || d.Config.Env[0].Index != 0 || d.Config.Env[0].Empty {
		t.Fatal("noms des variables absents", d.Config.Env)
	}
}

func TestContainerEnvironmentValuesRequireExactPositionAndName(t *testing.T) {
	id := strings.Repeat("a", 64)
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/containers/"+id+"/json" {
			t.Fatal("une révélation a tenté de modifier Docker", r.Method, r.URL)
		}
		_, _ = w.Write([]byte(`{"Id":"` + id + `","Name":"/stopped","Image":"image","Config":{"Env":["PASSWORD=first-secret","PASSWORD=second=secret","EMPTY=","SETTING=http://user:hidden-password@example.org","NO_EQUALS"]}}`))
	})
	d, err := c.ContainerDetails(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(d)
	if err != nil || strings.Contains(string(encoded), "secret") || strings.Contains(string(encoded), "hidden-password") || len(d.Config.Env) != 5 || !d.Config.Env[2].Empty || !d.Config.Env[4].Empty {
		t.Fatal("une valeur est entrée dans la fiche ordinaire", err)
	}
	for _, tc := range []struct {
		index      int
		name, want string
		missing    bool
	}{
		{0, "PASSWORD", "first-secret", false}, {1, "PASSWORD", "second=secret", false},
		{2, "EMPTY", "", false}, {3, "SETTING", "http://user:hidden-password@example.org", false},
		{4, "NO_EQUALS", "", false}, {-1, "PASSWORD", "", true}, {5, "PASSWORD", "", true},
		{0, "SETTING", "", true},
	} {
		value, err := c.ContainerEnvironmentValue(context.Background(), id, tc.index, tc.name)
		if tc.missing {
			if !errors.Is(err, ErrEnvironmentNotFound) || value != "" {
				t.Fatal("mauvaise variable révélée", tc.index, tc.name, err)
			}
		} else if err != nil || value != tc.want {
			t.Fatal("variable incorrecte", tc.index, tc.name, err)
		}
	}
}

func TestContainerDetailsRejectsMissingAndReplacedIdentity(t *testing.T) {
	for _, body := range []string{`{}`, `{"Id":"different","Name":"/replaced","Image":"image"}`} {
		c := testClient(t, func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(body)) })
		d, err := c.ContainerDetails(context.Background(), strings.Repeat("a", 64))
		if err == nil || d.ID != "" {
			t.Fatal("identité inconnue acceptée")
		}
		if value, err := c.ContainerEnvironmentValue(context.Background(), strings.Repeat("a", 64), 0, "PASSWORD"); err == nil || value != "" {
			t.Fatal("variable d’un conteneur remplacé révélée")
		}
	}
}

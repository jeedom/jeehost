package docker

import (
	"context"
	"encoding/json"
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
	if err != nil || strings.Contains(string(b), "private-secret") || strings.Contains(string(b), `"Env"`) || strings.Contains(string(b), `"Labels"`) || strings.Contains(string(b), `"Cmd"`) {
		t.Fatal("configuration privée exposée")
	}
}

func TestContainerDetailsRejectsMissingAndReplacedIdentity(t *testing.T) {
	for _, body := range []string{`{}`, `{"Id":"different","Name":"/replaced","Image":"image"}`} {
		c := testClient(t, func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(body)) })
		d, err := c.ContainerDetails(context.Background(), strings.Repeat("a", 64))
		if err == nil || d.ID != "" {
			t.Fatal("identité inconnue acceptée")
		}
	}
}

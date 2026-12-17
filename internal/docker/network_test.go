package docker

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
)

func TestServiceNetworkAndPublishedPortsRequests(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/networks/jeehost-stack":
			if r.Method != "GET" {
				t.Error(r.Method)
			}
			w.Write([]byte(`{"Id":"id","Name":"jeehost-stack","Driver":"bridge","Labels":{"owner":"instance"}}`))
		case "/networks/create":
			var b struct {
				Name, Driver   string
				CheckDuplicate bool
				Labels         map[string]string
			}
			if json.NewDecoder(r.Body).Decode(&b) != nil || b.Name != "jeehost-stack" || b.Driver != "bridge" || !b.CheckDuplicate || b.Labels["owner"] != "instance" {
				t.Error(b)
			}
			w.Write([]byte(`{"Id":"network"}`))
		case "/containers/create":
			var b Create
			if json.NewDecoder(r.Body).Decode(&b) != nil || b.HostConfig.PortBindings["80/tcp"][0].HostIP != "127.0.0.1" || b.HostConfig.PortBindings["80/tcp"][0].HostPort != "8080" || b.NetworkingConfig.EndpointsConfig["jeehost-stack"].Aliases[0] != "app" {
				t.Error(b)
			}
			w.Write([]byte(`{"Id":"container"}`))
		default:
			t.Error(r.URL)
		}
	})
	ctx := context.Background()
	network, err := c.Network(ctx, "jeehost-stack")
	if err != nil || network.Name != "jeehost-stack" || network.Labels["owner"] != "instance" {
		t.Fatal(network, err)
	}
	if err = c.CreateNetwork(ctx, "jeehost-stack", map[string]string{"owner": "instance"}); err != nil {
		t.Fatal(err)
	}
	var spec Create
	spec.Image = "repo@sha256:abc"
	spec.ExposedPorts = map[string]struct{}{"80/tcp": {}}
	spec.HostConfig.PortBindings = map[string][]PortBinding{"80/tcp": {{HostIP: "127.0.0.1", HostPort: "8080"}}}
	spec.NetworkingConfig = &NetworkingConfig{EndpointsConfig: map[string]EndpointSettings{"jeehost-stack": {Aliases: []string{"app"}}}}
	if _, err = c.CreateContainer(ctx, "app", spec); err != nil {
		t.Fatal(err)
	}
}

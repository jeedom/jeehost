package docker

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestStandaloneSnapshotPreservesConfigurationAndVolumes(t *testing.T) {
	var s Snapshot
	if err := json.Unmarshal([]byte(`{"Id":"`+strings.Repeat("a", 64)+`","Name":"/example","Image":"sha256:`+strings.Repeat("b", 64)+`","Config":{"Image":"redis:7","Hostname":"aaaaaaaaaaaa","Env":["PASSWORD=private"],"Entrypoint":["entry"],"WorkingDir":"/data","ExposedPorts":{"6379/tcp":{}},"Labels":{"custom":"value"}},"HostConfig":{"Binds":["/data"],"PortBindings":{"6379/tcp":[{"HostIp":"127.0.0.1","HostPort":"6380"}]},"RestartPolicy":{"Name":"unless-stopped"},"Memory":1048576,"NetworkMode":"example_net"},"Mounts":[{"Type":"volume","Name":"anonymous-existing","Destination":"/data","RW":true}],"NetworkSettings":{"Networks":{"example_net":{"IPAddress":"172.20.0.7","IPAMConfig":{"IPv4Address":"172.20.0.7","IPv6Address":"fd00::7"},"EndpointID":"runtime","Aliases":["example","aaaaaaaaaaaa"],"DriverOpts":{"test":"value"}}}}}`), &s); err != nil {
		t.Fatal(err)
	}
	data, err := s.RecreateSpec()
	if err != nil {
		t.Fatal(err)
	}
	var result struct {
		Image, Hostname, WorkingDir string
		Env, Entrypoint             []string
		HostConfig                  struct {
			Binds        []string
			Memory       int
			PortBindings map[string]any
		}
		NetworkingConfig struct{ EndpointsConfig map[string]map[string]any }
	}
	if err = json.Unmarshal(data, &result); err != nil {
		t.Fatal(err)
	}
	if result.Image != s.Image || result.Hostname != "" || result.WorkingDir != "/data" || result.Env[0] != "PASSWORD=private" || result.Entrypoint[0] != "entry" || result.HostConfig.Memory != 1048576 || len(result.HostConfig.PortBindings) != 1 || result.HostConfig.Binds[0] != "anonymous-existing:/data:rw" {
		t.Fatal(string(data))
	}
	endpoint := result.NetworkingConfig.EndpointsConfig["example_net"]
	if endpoint["IPAddress"] != nil || endpoint["EndpointID"] != nil || len(endpoint["Aliases"].([]any)) != 1 {
		t.Fatal(endpoint)
	}
	if ipam := endpoint["IPAMConfig"].(map[string]any); ipam["IPv4Address"] != "172.20.0.7" || ipam["IPv6Address"] != "fd00::7" {
		t.Fatal(ipam)
	}
	// Building the request must not mutate the saved original configuration.
	if string(s.Config["Image"]) != `"redis:7"` {
		t.Fatal("snapshot mutated")
	}
}

func TestStandaloneSnapshotRejectsUnsafeReplacements(t *testing.T) {
	for _, extra := range []string{`"HostConfig":{"AutoRemove":true}`, `"HostConfig":{},"State":{"Paused":true}`} {
		var s Snapshot
		_ = json.Unmarshal([]byte(`{"Id":"id","Image":"image","Config":{},`+extra+`}`), &s)
		if _, err := s.RecreateSpec(); err == nil {
			t.Fatal(extra)
		}
	}
}

func TestStandaloneSnapshotReusesLegacyLinkAliases(t *testing.T) {
	var s Snapshot
	if err := json.Unmarshal([]byte(`{"Id":"id","Name":"/app","Image":"image","Config":{},"HostConfig":{"Links":["/db:/app/database","cache:redis"]}}`), &s); err != nil {
		t.Fatal(err)
	}
	data, err := s.RecreateSpec()
	if err != nil {
		t.Fatal(err)
	}
	var result struct{ HostConfig struct{ Links []string } }
	if err = json.Unmarshal(data, &result); err != nil {
		t.Fatal(err)
	}
	if got := result.HostConfig.Links; len(got) != 2 || got[0] != "db:database" || got[1] != "cache:redis" {
		t.Fatal(got)
	}
}

func TestSnapshotAPIUsesFullCreateBodyAndNoShell(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/containers/create" || r.URL.Query().Get("name") != "example" {
			t.Error(r.Method, r.URL)
		}
		var body map[string]json.RawMessage
		if json.NewDecoder(r.Body).Decode(&body) != nil || body["Entrypoint"] == nil || body["HostConfig"] == nil {
			t.Error(body)
		}
		_, _ = w.Write([]byte(`{"Id":"new"}`))
	})
	if id, err := c.CreateSnapshot(context.Background(), "example", json.RawMessage(`{"Entrypoint":["start"],"HostConfig":{"Memory":1}}`)); err != nil || id != "new" {
		t.Fatal(id, err)
	}
}

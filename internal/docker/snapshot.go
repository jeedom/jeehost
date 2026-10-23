package docker

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"time"
)

// Snapshot retains the full create configuration, including fields the Jeedom
// client does not otherwise use. It contains secrets and must stay private.
type Snapshot struct {
	ID              string `json:"Id"`
	Name, Image     string
	Config          map[string]json.RawMessage
	HostConfig      map[string]json.RawMessage
	Mounts          []Mount
	State           struct{ Running, Paused bool }
	NetworkSettings struct {
		Networks map[string]map[string]json.RawMessage
	}
}

func (c *Client) Snapshot(ctx context.Context, id string) (Snapshot, error) {
	var s Snapshot
	err := c.json(ctx, "GET", c.API+"/containers/"+url.PathEscape(id)+"/json", nil, &s)
	return s, err
}

func (c *Client) Rename(ctx context.Context, id, name string) error {
	return c.json(ctx, "POST", c.API+"/containers/"+url.PathEscape(id)+"/rename?"+url.Values{"name": {name}}.Encode(), nil, nil)
}

func (c *Client) CreateSnapshot(ctx context.Context, name string, spec json.RawMessage) (string, error) {
	var response struct {
		ID string `json:"Id"`
	}
	err := c.jsonTimeout(ctx, "POST", c.API+"/containers/create?"+url.Values{"name": {name}}.Encode(), spec, &response, 90*time.Second)
	return response.ID, err
}

func raw(value any) json.RawMessage { data, _ := json.Marshal(value); return data }

// RecreateSpec uses the exact local image and pins anonymous volumes to their
// existing names. Runtime addresses and endpoint identifiers are never copied.
func (s Snapshot) RecreateSpec() (json.RawMessage, error) {
	if s.Config == nil || s.HostConfig == nil || s.ID == "" || s.Image == "" {
		return nil, errors.New("configuration du conteneur incomplète")
	}
	var autoRemove bool
	if json.Unmarshal(s.HostConfig["AutoRemove"], &autoRemove) == nil && autoRemove {
		return nil, errors.New("recréation indisponible pour un conteneur à suppression automatique")
	}
	if s.State.Paused {
		return nil, errors.New("reprenez le conteneur en pause avant de le recréer")
	}
	config := make(map[string]json.RawMessage, len(s.Config)+2)
	for k, v := range s.Config {
		config[k] = v
	}
	host := make(map[string]json.RawMessage, len(s.HostConfig))
	for k, v := range s.HostConfig {
		host[k] = v
	}
	config["Image"] = raw(s.Image)
	var networkMode string
	_ = json.Unmarshal(host["NetworkMode"], &networkMode)
	var hostname string
	_ = json.Unmarshal(config["Hostname"], &hostname)
	if hostname == s.ID[:min(12, len(s.ID))] {
		config["Hostname"] = raw("")
	}
	if networkMode == "host" || strings.HasPrefix(networkMode, "container:") {
		delete(config, "Hostname")
		delete(config, "Domainname")
	}
	// Link names refer to the old container identity and cannot be faithfully
	// transplanted by a standalone replacement.
	var links []string
	_ = json.Unmarshal(host["Links"], &links)
	if len(links) > 0 {
		return nil, errors.New("recréation indisponible avec des liens Docker historiques")
	}
	var binds []string
	_ = json.Unmarshal(host["Binds"], &binds)
	var mounts []map[string]json.RawMessage
	_ = json.Unmarshal(host["Mounts"], &mounts)
	for _, m := range s.Mounts {
		if m.Type != "volume" {
			continue
		}
		if m.Name == "" {
			return nil, errors.New("identité d’un volume persistant manquante")
		}
		found := false
		for _, existing := range mounts {
			var target string
			_ = json.Unmarshal(existing["Target"], &target)
			if target == m.Destination {
				existing["Source"] = raw(m.Name)
				found = true
			}
		}
		for i, bind := range binds {
			parts := strings.Split(bind, ":")
			if len(parts) >= 2 && parts[1] == m.Destination {
				found = true
			}
			if len(parts) == 1 && parts[0] == m.Destination {
				mode := "rw"
				if !m.RW {
					mode = "ro"
				}
				binds[i] = m.Name + ":" + m.Destination + ":" + mode
				found = true
			}
		}
		if !found {
			mode := "rw"
			if !m.RW {
				mode = "ro"
			}
			binds = append(binds, m.Name+":"+m.Destination+":"+mode)
		}
	}
	host["Binds"], host["Mounts"] = raw(binds), raw(mounts)
	networks := make(map[string]map[string]json.RawMessage)
	for name, endpoint := range s.NetworkSettings.Networks {
		var ipam struct{ IPv4Address, IPv6Address string }
		_ = json.Unmarshal(endpoint["IPAMConfig"], &ipam)
		if ipam.IPv4Address != "" || ipam.IPv6Address != "" {
			return nil, errors.New("recréation indépendante indisponible avec une adresse IP Docker fixe")
		}
		clean := map[string]json.RawMessage{}
		for _, key := range []string{"IPAMConfig", "Links", "DriverOpts", "GwPriority"} {
			if value, ok := endpoint[key]; ok {
				clean[key] = value
			}
		}
		var aliases []string
		_ = json.Unmarshal(endpoint["Aliases"], &aliases)
		kept := []string{}
		for _, alias := range aliases {
			if alias != s.ID && alias != s.ID[:min(12, len(s.ID))] {
				kept = append(kept, alias)
			}
		}
		if len(kept) > 0 {
			clean["Aliases"] = raw(kept)
		}
		networks[name] = clean
	}
	config["HostConfig"] = raw(host)
	config["NetworkingConfig"] = raw(map[string]any{"EndpointsConfig": networks})
	return json.Marshal(config)
}

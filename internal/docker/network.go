package docker

import (
	"context"
	"net/url"
)

type PortBinding struct {
	HostIP   string `json:"HostIp"`
	HostPort string
}
type NetworkingConfig struct{ EndpointsConfig map[string]EndpointSettings }
type EndpointSettings struct{ Aliases []string }
type Network struct {
	ID           string `json:"Id"`
	Name, Driver string
	Internal     bool
	Labels       map[string]string
}

func (c *Client) Network(ctx context.Context, name string) (Network, error) {
	var n Network
	err := c.json(ctx, "GET", c.API+"/networks/"+url.PathEscape(name), nil, &n)
	return n, err
}
func (c *Client) CreateNetwork(ctx context.Context, name string, labels map[string]string) error {
	request := struct {
		Name, Driver   string
		CheckDuplicate bool
		Labels         map[string]string
	}{name, "bridge", true, labels}
	var result struct {
		ID string `json:"Id"`
	}
	return c.json(ctx, "POST", c.API+"/networks/create", request, &result)
}

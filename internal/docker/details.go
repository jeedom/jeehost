package docker

import (
	"context"
	"errors"
	"net/url"
)

// ContainerDetails is an explicit allowlist for the human configuration view.
// Never add environment values, commands, labels, healthcheck commands, logging
// options or the raw inspect/snapshot here: they can contain credentials.
type ContainerDetails struct {
	ID                                    string `json:"Id"`
	Name, Image, Created, AppArmorProfile string
	RestartCount                          int
	Config                                struct {
		Image, Hostname, User, WorkingDir string
		ExposedPorts                      map[string]struct{}
		Tty                               bool
		StopTimeout                       *int
	}
	HostConfig struct {
		NetworkMode, PidMode, IpcMode, UTSMode, UsernsMode, CgroupnsMode                         string
		Privileged, ReadonlyRootfs, AutoRemove, Init                                             bool
		CapAdd, CapDrop, GroupAdd, SecurityOpt, DeviceCgroupRules                                []string
		Devices                                                                                  []DeviceMapping
		RestartPolicy                                                                            RestartPolicy
		Runtime                                                                                  string
		DNS                                                                                      []string `json:"Dns"`
		DNSSearch                                                                                []string `json:"DnsSearch"`
		ExtraHosts                                                                               []string
		PortBindings                                                                             map[string][]PortBinding
		Tmpfs                                                                                    map[string]string
		Memory, MemoryReservation, MemorySwap, NanoCpus, CpuQuota, CpuPeriod, CpuShares, ShmSize int64
		CpusetCpus, CpusetMems                                                                   string
		PidsLimit                                                                                *int64
		LogConfig                                                                                struct{ Type string }
	}
	Mounts []struct {
		Type, Name, Source, Destination, Mode, Propagation string
		RW                                                 bool
	}
	State struct {
		Status, StartedAt, FinishedAt string
		ExitCode                      int
		OOMKilled                     bool
		Health                        struct{ Status string }
	}
	NetworkSettings struct {
		Networks map[string]struct {
			IPAddress, GlobalIPv6Address, Gateway, IPv6Gateway, MacAddress string
			Aliases                                                        []string
		}
	}
}

func (c *Client) ContainerDetails(ctx context.Context, id string) (ContainerDetails, error) {
	var d ContainerDetails
	err := c.json(ctx, "GET", c.API+"/containers/"+url.PathEscape(id)+"/json", nil, &d)
	if err != nil {
		return ContainerDetails{}, err
	}
	if d.ID != id || d.Image == "" || d.Name == "" {
		return ContainerDetails{}, errors.New("identité ou configuration du conteneur indisponible")
	}
	return d, nil
}

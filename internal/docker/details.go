package docker

import (
	"context"
	"errors"
	"net/url"
	"strings"
)

// ContainerDetails is an explicit allowlist for the human configuration view.
// Environment metadata contains names only; values require a separate read.
// Never add commands, labels, healthcheck commands, logging options or a raw
// inspect/snapshot here: they can contain credentials.
type ContainerDetails struct {
	ID                                    string `json:"Id"`
	Name, Image, Created, AppArmorProfile string
	RestartCount                          int
	Config                                ContainerConfigDetails
	HostConfig                            struct {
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

type ContainerConfigDetails struct {
	Image, Hostname, User, WorkingDir string
	ExposedPorts                      map[string]struct{}
	Tty                               bool
	StopTimeout                       *int
	Env                               []ContainerEnvironmentVariable
}

// No value, value length or secret heuristic is exposed in the regular view.
type ContainerEnvironmentVariable struct {
	Index int    `json:"index"`
	Name  string `json:"name"`
	Empty bool   `json:"empty"`
}

var ErrEnvironmentNotFound = errors.New("variable d’environnement indisponible ; actualisez la configuration")

func (c *Client) ContainerDetails(ctx context.Context, id string) (ContainerDetails, error) {
	var d ContainerDetails
	// Keep Docker's raw Env local to this read; only metadata enters the DTO.
	inspected := struct {
		*ContainerDetails
		Config struct {
			ContainerConfigDetails
			Env []string
		}
	}{ContainerDetails: &d}
	err := c.json(ctx, "GET", c.API+"/containers/"+url.PathEscape(id)+"/json", nil, &inspected)
	if err != nil {
		return ContainerDetails{}, err
	}
	if d.ID != id || d.Image == "" || d.Name == "" {
		return ContainerDetails{}, errors.New("identité ou configuration du conteneur indisponible")
	}
	d.Config = inspected.Config.ContainerConfigDetails
	d.Config.Env = make([]ContainerEnvironmentVariable, 0, len(inspected.Config.Env))
	for index, entry := range inspected.Config.Env {
		name, value, _ := strings.Cut(entry, "=")
		d.Config.Env = append(d.Config.Env, ContainerEnvironmentVariable{Index: index, Name: name, Empty: value == ""})
	}
	return d, nil
}

// ContainerEnvironmentValue returns only the requested value, after checking
// the exact immutable container ID and the variable's position and name.
func (c *Client) ContainerEnvironmentValue(ctx context.Context, id string, index int, name string) (string, error) {
	var inspected struct {
		ID          string `json:"Id"`
		Name, Image string
		Config      struct{ Env []string }
	}
	if err := c.json(ctx, "GET", c.API+"/containers/"+url.PathEscape(id)+"/json", nil, &inspected); err != nil {
		return "", err
	}
	if inspected.ID != id || inspected.Image == "" || inspected.Name == "" {
		return "", errors.New("identité ou configuration du conteneur indisponible")
	}
	if index < 0 || index >= len(inspected.Config.Env) {
		return "", ErrEnvironmentNotFound
	}
	currentName, value, _ := strings.Cut(inspected.Config.Env[index], "=")
	if currentName != name {
		return "", ErrEnvironmentNotFound
	}
	return value, nil
}

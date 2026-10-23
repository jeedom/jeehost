package deploy

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net"
	"slices"
	"strconv"

	"github.com/jeedom/jeego/internal/docker"
)

// Request ports replace the editable bindings of each named member. The local
// bindings in the trusted manifest remain available to integrations on the host.
func serviceWithPorts(d ServiceManifest, values map[string]string, ports map[string][]ServicePort) (ServiceManifest, error) {
	d.Containers = slices.Clone(d.Containers)
	for key, bindings := range ports {
		i := slices.IndexFunc(d.Containers, func(c ServiceContainer) bool { return c.ID == key })
		if i < 0 {
			return d, errors.New("conteneur inconnu dans ports")
		}
		if d.Containers[i].Network == "host" {
			return d, errors.New("publication de ports indisponible en réseau hôte")
		}
		if len(bindings) > 64 {
			return d, errors.New("64 correspondances de ports maximum par conteneur")
		}
		for _, p := range bindings {
			if err := validateServiceBinding(p); err != nil {
				return d, err
			}
		}
		d.Containers[i].Ports = slices.Clone(bindings)
	}
	return d, d.validatePorts(values)
}

func validateServiceBinding(p ServicePort) error {
	n, err := strconv.Atoi(p.Host)
	if err != nil || n < 1 || n > 65535 || p.Host != strconv.Itoa(n) || p.Container < 1 || p.Container > 65535 || !slices.Contains([]string{"", "tcp", "udp"}, p.Protocol) || (p.Address != "" && net.ParseIP(p.Address) == nil) {
		return errors.New("correspondance de ports invalide (ports 1–65535, adresse IP et TCP/UDP requis)")
	}
	return nil
}

func equalServicePortBindings(a, b map[string][]docker.PortBinding) bool {
	// Docker inspect may return {} instead of null for absent publications.
	// Keep checking every actual binding without treating that representation
	// difference as a foreign or modified container.
	return maps.EqualFunc(a, b, func(a, b []docker.PortBinding) bool { return slices.Equal(a, b) })
}

func resolvedServicePorts(c ServiceContainer, values map[string]string) []ServicePort {
	result := make([]ServicePort, 0, len(c.Ports)+len(c.LocalPorts))
	for _, p := range c.Ports {
		p.Host = expandService(p.Host, values)
		if p.Address == "" {
			p.Address = "127.0.0.1"
		}
		if ip := net.ParseIP(p.Address); ip != nil {
			p.Address = ip.String()
		}
		if p.Protocol == "" {
			p.Protocol = "tcp"
		}
		result = append(result, p)
	}
	for _, local := range c.LocalPorts {
		local.Address, local.Protocol = "127.0.0.1", "tcp"
		if !slices.ContainsFunc(result, func(p ServicePort) bool {
			return p.Host == local.Host && p.Container == local.Container && p.Protocol == "tcp" && (p.Address == "127.0.0.1" || p.Address == "0.0.0.0")
		}) {
			result = append(result, local)
		}
	}
	return result
}

func serviceAddressesOverlap(a, b string) bool {
	if a == "" {
		a = "127.0.0.1"
	}
	if b == "" {
		b = "127.0.0.1"
	}
	return net.ParseIP(a).Equal(net.ParseIP(b)) || a == "0.0.0.0" || b == "0.0.0.0" || a == "::" || b == "::"
}

func editableServicePorts(d ServiceManifest, values map[string]string, overrides map[string][]ServicePort) map[string][]ServicePort {
	result := map[string][]ServicePort{}
	for _, c := range d.Containers {
		if c.Network == "host" {
			continue
		}
		if ports, ok := overrides[c.ID]; ok {
			c.Ports = ports
		}
		c.LocalPorts = nil
		result[c.ID] = resolvedServicePorts(c, values)
	}
	return result
}

func (p ServicePlan) portDefinition() ServiceManifest {
	// Plans are validated when loaded or prepared. Building a member's spec
	// must not revalidate every other member and binding on each observation.
	d := p.Definition
	d.Containers = slices.Clone(d.Containers)
	for i := range d.Containers {
		if ports, ok := p.Ports[d.Containers[i].ID]; ok {
			d.Containers[i].Ports = ports
		}
	}
	return d
}

// Validate the private network before replacing a broker using host networking.
func ensureServiceNetwork(ctx context.Context, e serviceNetworkEngine, name, id, role string) error {
	n, err := e.Network(ctx, name)
	if errors.Is(err, docker.ErrNotFound) {
		if err = e.CreateNetwork(ctx, name, labels(id, role)); err != nil {
			return err
		}
		n, err = e.Network(ctx, name)
	}
	if err != nil {
		return err
	}
	if n.Name != name || n.Driver != "bridge" || n.Internal || !owned(n.Labels, id, role) {
		return fmt.Errorf("réseau %s non reconnu", name)
	}
	return nil
}

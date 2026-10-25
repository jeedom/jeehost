package deploy

import (
	"maps"
	"slices"
	"sync"
)

// Decode and validate only immutable, embedded JSON once. Never return these
// originals to a caller: request-specific ports/parameters may alter a manifest.
var builtinServiceManifests = sync.OnceValues(func() ([]ServiceManifest, error) {
	entries, err := serviceFiles.ReadDir("services")
	if err != nil {
		return nil, err
	}
	result := make([]ServiceManifest, 0, len(entries))
	for _, entry := range entries {
		data, err := serviceFiles.ReadFile("services/" + entry.Name())
		if err != nil {
			return nil, err
		}
		d, err := decodeService(data)
		if err != nil {
			return nil, err
		}
		result = append(result, d)
	}
	return result, nil
})

func cloneServiceManifest(d ServiceManifest) ServiceManifest {
	d.Parameters = slices.Clone(d.Parameters)
	for i := range d.Parameters {
		p := &d.Parameters[i]
		p.Choices = slices.Clone(p.Choices)
		if p.Min != nil {
			v := *p.Min
			p.Min = &v
		}
		if p.Max != nil {
			v := *p.Max
			p.Max = &v
		}
	}
	d.Containers = slices.Clone(d.Containers)
	for i := range d.Containers {
		c := &d.Containers[i]
		c.Entrypoint = slices.Clone(c.Entrypoint)
		c.Capabilities = slices.Clone(c.Capabilities)
		c.Devices = slices.Clone(c.Devices)
		c.Command = slices.Clone(c.Command)
		c.Environment = maps.Clone(c.Environment)
		c.DependsOn = slices.Clone(c.DependsOn)
		c.Ports = slices.Clone(c.Ports)
		c.LocalPorts = slices.Clone(c.LocalPorts)
		c.Mounts = slices.Clone(c.Mounts)
		if c.Web != nil {
			v := *c.Web
			c.Web = &v
		}
	}
	return d
}

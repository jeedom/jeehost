package deploy

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/jeedom/jeehost/internal/docker"
)

func TestServiceValidationChecksOwnershipOnly(t *testing.T) {
	m, e, d := catalogFixture(t)
	if err := runCatalog(m, d, "install", ServiceRequest{}); err != nil {
		t.Fatal(err)
	}
	s, err := m.loadServiceState(d.ID)
	if err != nil {
		t.Fatal(err)
	}
	original := e.members["jeehost-stack-db"]
	if len(original.Mounts) == 0 || original.Mounts[0].Type != "volume" {
		t.Fatal("fixture without data volume", original.Mounts)
	}
	clone := func() docker.Container {
		c := original
		c.Config.Labels = maps.Clone(original.Config.Labels)
		c.Config.Env = slices.Clone(original.Config.Env)
		c.Mounts = slices.Clone(original.Mounts)
		return c
	}
	// Réglages rétablis par une recréation : acceptés.
	drift := clone()
	drift.Config.User, drift.Config.Cmd = "0:0", []string{"sh"}
	drift.Config.Env = append(drift.Config.Env, "EXTRA=1")
	drift.Config.StopTimeout = 5
	drift.HostConfig.Privileged, drift.HostConfig.Binds = true, []string{"/srv:/srv"}
	drift.HostConfig.NetworkMode, drift.HostConfig.RestartPolicy = "host", docker.RestartPolicy{Name: "no"}
	drift.HostConfig.LogConfig.Type = "local"
	drift.Mounts = append(drift.Mounts, docker.Mount{Type: "tmpfs", Destination: "/tmp"})
	if err := validateServiceContainer(drift, s, s.Current, 0); err != nil {
		t.Fatal("configuration drift rejected", err)
	}
	// Identité et données : toujours refusées.
	for name, mutate := range map[string]func(*docker.Container){
		"label":  func(c *docker.Container) { c.Config.Labels["io.jeehost.instance"] = "foreign" },
		"name":   func(c *docker.Container) { c.Name = "/other" },
		"id":     func(c *docker.Container) { c.ID = strings.Repeat("9", 64) },
		"image":  func(c *docker.Container) { c.Image = "sha256:" + strings.Repeat("0", 64) },
		"volume": func(c *docker.Container) { c.Mounts[0].Name = "foreign-data" },
		"target": func(c *docker.Container) { c.Mounts[0].Destination = "/elsewhere" },
	} {
		c := clone()
		mutate(&c)
		if validateServiceContainer(c, s, s.Current, 0) == nil {
			t.Fatal(name, "accepted")
		}
	}
	bad := clone()
	bad.Mounts[0].Name = "foreign-data"
	e.members["jeehost-stack-db"] = bad
	stops := e.stops
	if err := runCatalog(m, d, "stop", ServiceRequest{}); err == nil || e.stops != stops {
		t.Fatal("foreign data volume accepted", err)
	}
}

package deploy

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"

	"github.com/jeedom/jeehost/internal/docker"
)

// Keys are logical service member/volume IDs. Keep prepared volumes even if a
// new definition stops mounting them or the service has been removed.
type ServiceResources struct {
	Containers map[string]string `json:"containers"`
	Volumes    map[string]string `json:"volumes"`
	Network    string            `json:"network,omitempty"`
}

// Keep this layout stable for v1 files. New installations can select a
// different default prefix without changing the historical mapping.
const defaultServicePrefix = "jeehost-"

func (r *ServiceResources) extend(d ServiceManifest, prefix string) {
	base := prefix + d.ID
	if r.Containers == nil {
		r.Containers = map[string]string{}
	}
	if r.Volumes == nil {
		r.Volumes = map[string]string{}
	}
	for _, c := range d.Containers {
		if _, ok := r.Containers[c.ID]; !ok {
			r.Containers[c.ID] = base + "-" + c.ID
		}
		if c.Network != "host" && r.Network == "" {
			r.Network = base
		}
		for _, mount := range c.Mounts {
			if _, ok := r.Volumes[mount.Source]; mount.Type == "volume" && !ok {
				r.Volumes[mount.Source] = base + "-" + mount.Source
			}
		}
	}
}

func (s *ServiceState) migrate() error {
	r := &s.Resources
	invalid := errors.New("version ou ressources Docker du service invalides")
	if s.SchemaVersion == 1 && r.Containers == nil && r.Volumes == nil && r.Network == "" {
		// The v1 convention is used only to populate missing physical bindings.
		r.extend(s.Current.Definition, "jeehost-")
		if s.Pending != nil {
			r.extend(s.Pending.Definition, "jeehost-")
		}
		for key := range s.PreparedVolumes {
			r.Volumes[key] = "jeehost-" + s.Current.Definition.ID + "-" + key
		}
		s.SchemaVersion = 2
	}
	if s.SchemaVersion != 2 || r.Containers == nil || r.Volumes == nil {
		return invalid
	}
	for _, names := range []map[string]string{r.Containers, r.Volumes} {
		seen := map[string]bool{}
		for key, name := range names {
			if !serviceKey.MatchString(key) || !resourceName.MatchString(name) || seen[name] {
				return invalid
			}
			seen[name] = true
		}
	}
	for key := range s.PreparedVolumes {
		if r.Volumes[key] == "" {
			return invalid
		}
	}
	if r.Network != "" && (!resourceName.MatchString(r.Network) || r.Network == "host" || r.Network == "none" || r.Network == "bridge") {
		return invalid
	}
	for _, plan := range []*ServicePlan{&s.Current, s.Pending} {
		if plan == nil {
			continue
		}
		for _, c := range plan.Definition.Containers {
			if r.Containers[c.ID] == "" || (c.Network != "host" && r.Network == "") {
				return invalid
			}
			for _, mount := range c.Mounts {
				if mount.Type == "volume" && r.Volumes[mount.Source] == "" {
					return invalid
				}
			}
		}
	}
	return nil
}

// An in-flight replacement can have either the old or the new ID. Only
// inspect by name when neither exists (lost create response or collision).
func (s ServiceState) container(ctx context.Context, e Engine, key string) (docker.Container, error) {
	for _, plan := range []*ServicePlan{s.Pending, &s.Current} {
		if plan == nil {
			continue
		}
		for _, member := range plan.Members {
			if member.Key != key || member.ContainerID == "" {
				continue
			}
			c, err := e.Container(ctx, member.ContainerID)
			if !errors.Is(err, docker.ErrNotFound) {
				return c, err
			}
		}
	}
	return e.Container(ctx, s.Resources.Containers[key])
}

// Inventory persistent data without publishing host paths or parameters.
func (s ServiceState) storage() (map[string]string, []string) {
	volumes := map[string]string{}
	paths := map[string]bool{}
	for key := range s.PreparedVolumes {
		volumes[key] = s.Resources.Volumes[key]
	}
	for _, plan := range []*ServicePlan{&s.Current, s.Pending} {
		if plan == nil {
			continue
		}
		for _, c := range plan.Definition.Containers {
			for _, mount := range c.Mounts {
				if !mount.enabled(plan.Parameters) {
					continue
				}
				if path, ok := strings.CutPrefix(mount.Source, "jeedom:"); mount.Type == "bind" && ok {
					paths[path] = true
				}
			}
		}
	}
	return volumes, slices.Sorted(maps.Keys(paths))
}

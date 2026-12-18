package deploy

import (
	"context"
	"errors"
	"regexp"
	"strings"

	"github.com/jeedom/jeehost/internal/docker"
)

// The names describe the physical resources, never their ownership. Keep the
// v1 layout frozen even if the defaults for new installations change later.
type JeedomResources struct {
	Container string `json:"container"`
	HTML      string `json:"html_volume"`
	SQL       string `json:"sql_volume"`
}

var resourceName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]*$`)

func defaultResources() JeedomResources {
	return JeedomResources{ContainerName, HTMLVolume, SQLVolume}
}

// Migrate in memory only. Only a normal, locked save commits the new schema.
func (s *State) migrate() error {
	if s.SchemaVersion == 1 && s.Resources == (JeedomResources{}) {
		s.Resources = JeedomResources{"jeehost-jeedom", "jeehost-jeedom-html", "jeehost-jeedom-mysql"}
		s.SchemaVersion = 2
	}
	r := s.Resources
	if s.SchemaVersion != 2 || !resourceName.MatchString(r.Container) || !resourceName.MatchString(r.HTML) || !resourceName.MatchString(r.SQL) || r.HTML == r.SQL {
		return errors.New("version ou ressources Docker de Jeedom invalides")
	}
	return nil
}

// An existing ID survives docker rename. When absent, inspect the planned
// name to detect a collision or resume an interrupted create. The caller must
// still validate the returned container before using it.
func (s State) container(ctx context.Context, e Engine) (docker.Container, error) {
	if s.ContainerID != "" {
		c, err := e.Container(ctx, s.ContainerID)
		if !errors.Is(err, docker.ErrNotFound) {
			return c, err
		}
	}
	return e.Container(ctx, s.Resources.Container)
}

func matchesContainer(c docker.Container, name, id string) bool {
	if id == "" {
		return c.Name == "/"+name
	}
	return c.ID == id && resourceName.MatchString(strings.TrimPrefix(c.Name, "/"))
}

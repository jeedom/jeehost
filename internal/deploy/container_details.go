package deploy

import (
	"context"
	"errors"
	"time"

	"github.com/jeedom/jeego/internal/docker"
	"github.com/jeedom/jeego/internal/lock"
)

var ErrContainerID = errors.New("identifiant Docker complet requis")

// ContainerDetails reads the exact container clicked in the human interface,
// including stopped/external containers and configurations changed outside Jeego.
// It never returns a cached report or follows a name to a replacement container.
func (m *Manager) ContainerDetails(ctx context.Context, id string) (docker.ContainerDetails, error) {
	if !containerIDPattern.MatchString(id) {
		return docker.ContainerDetails{}, ErrContainerID
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	l, err := lock.AcquireRead(m.Tasks.LockPath)
	if err != nil {
		return docker.ContainerDetails{}, err
	}
	defer l.Close()
	e, err := m.serviceEngine(ctx)
	if err != nil {
		return docker.ContainerDetails{}, err
	}
	defer e.Close()
	reader, ok := e.(interface {
		ContainerDetails(context.Context, string) (docker.ContainerDetails, error)
	})
	if !ok {
		return docker.ContainerDetails{}, errors.New("configuration Docker indisponible")
	}
	return reader.ContainerDetails(ctx, id)
}

package deploy

import (
	"context"
	"errors"
	"time"

	"github.com/jeedom/jeehost/internal/docker"
	"github.com/jeedom/jeehost/internal/lock"
)

var ErrContainerID = errors.New("identifiant Docker complet requis")

// ContainerDetails reads the exact container clicked in the human interface,
// including stopped/external containers and configurations changed outside Jeehost.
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

// ContainerEnvironmentValue is an explicit, uncached human read. Secrets never
// enter tasks, observations, deployment state or the machine API.
func (m *Manager) ContainerEnvironmentValue(ctx context.Context, id string, index int, name string) (string, error) {
	if !containerIDPattern.MatchString(id) {
		return "", ErrContainerID
	}
	if index < 0 || name == "" {
		return "", docker.ErrEnvironmentNotFound
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	l, err := lock.AcquireRead(m.Tasks.LockPath)
	if err != nil {
		return "", err
	}
	defer l.Close()
	e, err := m.serviceEngine(ctx)
	if err != nil {
		return "", err
	}
	defer e.Close()
	reader, ok := e.(interface {
		ContainerEnvironmentValue(context.Context, string, int, string) (string, error)
	})
	if !ok {
		return "", errors.New("configuration Docker indisponible")
	}
	return reader.ContainerEnvironmentValue(ctx, id, index, name)
}

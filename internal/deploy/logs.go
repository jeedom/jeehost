package deploy

import (
	"context"
	"errors"
	"time"

	"github.com/jeedom/jeehost/internal/docker"
	"github.com/jeedom/jeehost/internal/lock"
	"github.com/jeedom/jeehost/internal/logs"
)

// LogSnapshot only exposes known containers after checking their ownership.
// The read lock also excludes replacement/removal for the duration of the read.
func (m *Manager) LogSnapshot(ctx context.Context, source string, before ...string) (logs.Snapshot, error) {
	if source != "jeedom" {
		return logs.Snapshot{}, errors.New("source de journaux Docker inconnue")
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	l, err := lock.AcquireRead(m.Tasks.LockPath)
	if err != nil {
		return logs.Snapshot{}, err
	}
	defer l.Close()
	e, err := m.serviceEngine(ctx)
	if err != nil {
		return logs.Snapshot{}, err
	}
	defer e.Close()
	c, err := e.Container(ctx, ContainerName)
	if err != nil {
		return logs.Snapshot{}, err
	}
	s, err := LoadState(m.StatePath)
	if err != nil {
		return logs.Snapshot{}, err
	}
	if err := m.validateContainer(c, s); err != nil {
		return logs.Snapshot{}, err
	}
	return readDockerLogs(ctx, e, c, before)
}

func readDockerLogs(ctx context.Context, e Engine, c docker.Container, before []string) (logs.Snapshot, error) {
	if len(before) > 0 {
		if reader, ok := e.(interface {
			LogPage(context.Context, string, bool, string) (logs.Snapshot, error)
		}); ok {
			return reader.LogPage(ctx, c.ID, c.Config.Tty, before[0])
		}
	} else if reader, ok := e.(interface {
		LogSnapshot(context.Context, string, bool) (logs.Snapshot, error)
	}); ok {
		return reader.LogSnapshot(ctx, c.ID, c.Config.Tty)
	}
	return logs.Snapshot{}, errors.New("journaux Docker indisponibles")
}

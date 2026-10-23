package deploy

import (
	"context"
	"errors"
	"time"

	"github.com/jeedom/jeego/internal/lock"
	"github.com/jeedom/jeego/internal/logs"
)

// LogSnapshot only exposes known containers after checking their ownership.
// The read lock also excludes replacement/removal for the duration of the read.
func (m *Manager) LogSnapshot(ctx context.Context, source string) (logs.Snapshot, error) {
	if source != "jeedom" && source != "mosquitto" {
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
	name := ContainerName
	if source == "mosquitto" {
		name = MosquittoName
	}
	c, err := e.Container(ctx, name)
	if err != nil {
		return logs.Snapshot{}, err
	}
	if source == "mosquitto" {
		s, loadErr := m.loadMosquitto()
		if loadErr != nil {
			return logs.Snapshot{}, loadErr
		}
		err = validateMosquitto(c, s)
	} else {
		s, loadErr := LoadState(m.StatePath)
		if loadErr != nil {
			return logs.Snapshot{}, loadErr
		}
		err = m.validateContainer(c, s)
	}
	if err != nil {
		return logs.Snapshot{}, err
	}
	reader, ok := e.(interface {
		LogSnapshot(context.Context, string, bool) (logs.Snapshot, error)
	})
	if !ok {
		return logs.Snapshot{}, errors.New("journaux Docker indisponibles")
	}
	return reader.LogSnapshot(ctx, c.ID, c.Config.Tty)
}

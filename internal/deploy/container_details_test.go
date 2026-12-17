package deploy

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jeedom/jeehost/internal/docker"
	"github.com/jeedom/jeehost/internal/lock"
	"github.com/jeedom/jeehost/internal/tasks"
)

type detailsEngine struct {
	Engine
	id     string
	closes int
}

func (e *detailsEngine) Negotiate(context.Context) (docker.Version, error) {
	return docker.Version{}, nil
}
func (e *detailsEngine) Close() { e.closes++ }
func (e *detailsEngine) ContainerDetails(ctx context.Context, id string) (docker.ContainerDetails, error) {
	deadline, ok := ctx.Deadline()
	if !ok || time.Until(deadline) > 5*time.Second {
		return docker.ContainerDetails{}, errors.New("lecture non bornée")
	}
	e.id = id
	return docker.ContainerDetails{ID: id, Name: "/stopped-external"}, nil
}
func (e *detailsEngine) ContainerEnvironmentValue(ctx context.Context, id string, index int, name string) (string, error) {
	deadline, ok := ctx.Deadline()
	if !ok || time.Until(deadline) > 5*time.Second {
		return "", errors.New("lecture non bornée")
	}
	e.id = id
	if index != 1 || name != "PASSWORD" {
		return "", docker.ErrEnvironmentNotFound
	}
	return "test-secret", nil
}
func TestContainerDetailsUsesExactIDReadLockAndNoPersistedState(t *testing.T) {
	m := New(tasks.New(t.TempDir(), t.TempDir()), "observation only")
	e := &detailsEngine{}
	m.Engine = func() (Engine, error) { return e, nil }
	for _, id := range []string{"jeedom", "../../etc/shadow", strings.Repeat("a", 12), strings.Repeat("g", 64)} {
		if _, err := m.ContainerDetails(context.Background(), id); !errors.Is(err, ErrContainerID) {
			t.Fatal(id, err)
		}
		if _, err := m.ContainerEnvironmentValue(context.Background(), id, 1, "PASSWORD"); !errors.Is(err, ErrContainerID) {
			t.Fatal(id, err)
		}
	}
	id := strings.Repeat("a", 64)
	l, err := lock.Acquire(m.Tasks.LockPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = m.ContainerDetails(context.Background(), id); !errors.Is(err, lock.ErrBusy) {
		t.Fatal(err)
	}
	if _, err = m.ContainerEnvironmentValue(context.Background(), id, 1, "PASSWORD"); !errors.Is(err, lock.ErrBusy) {
		t.Fatal(err)
	}
	_ = l.Close()
	if e.closes != 0 || e.id != "" {
		t.Fatal("Docker appelé avant validation ou pendant une mutation")
	}
	d, err := m.ContainerDetails(context.Background(), id)
	if err != nil || d.ID != id || e.id != id || e.closes != 1 {
		t.Fatal(d, err, e)
	}
	value, err := m.ContainerEnvironmentValue(context.Background(), id, 1, "PASSWORD")
	if err != nil || value != "test-secret" || e.closes != 2 {
		t.Fatal("révélation ou fermeture du lecteur incorrecte", err, e.closes)
	}
	items, err := m.Tasks.List()
	if err != nil || len(items) != 0 {
		t.Fatal("une lecture a créé une tâche", err)
	}
}

package deploy

import (
	"context"
	"errors"
	"testing"

	"github.com/jeedom/jeego/internal/lock"
	"github.com/jeedom/jeego/internal/logs"
)

type logEngine struct {
	Engine
	calls  int
	lastID string
}

func (e *logEngine) LogSnapshot(_ context.Context, id string, _ bool) (logs.Snapshot, error) {
	e.calls++
	e.lastID = id
	return logs.Snapshot{Logs: "container output"}, nil
}

func TestLogSnapshotsValidateManagedContainersAndLock(t *testing.T) {
	for _, source := range []string{"jeedom", "mosquitto"} {
		t.Run(source, func(t *testing.T) {
			var m *Manager
			var e *logEngine
			var corrupt func()
			if source == "jeedom" {
				manager, f := fixture(t)
				m = manager
				run(t, m)
				e = &logEngine{Engine: f}
				corrupt = func() { f.container.Config.Labels["io.jeego.installation"] = "foreign"; f.container.ID = "foreign" }
			} else {
				manager, f, _ := setupBroker(t)
				m = manager
				if err := runBroker(m, "install"); err != nil {
					t.Fatal(err)
				}
				e = &logEngine{Engine: f}
				corrupt = func() { f.broker.ID = "foreign"; f.broker.Config.Labels = map[string]string{} }
			}
			m.Engine = func() (Engine, error) { return e, nil }
			out, err := m.LogSnapshot(context.Background(), source)
			if err != nil || out.Logs != "container output" || e.calls != 1 || e.lastID == "" {
				t.Fatal(out, err, e.calls)
			}
			l, err := lock.Acquire(m.Tasks.LockPath)
			if err != nil {
				t.Fatal(err)
			}
			_, err = m.LogSnapshot(context.Background(), source)
			l.Close()
			if !errors.Is(err, lock.ErrBusy) || e.calls != 1 {
				t.Fatal("read did not exclude mutation", err)
			}
			corrupt()
			if _, err = m.LogSnapshot(context.Background(), source); err == nil || e.calls != 1 {
				t.Fatal("foreign logs exposed", err)
			}
			if _, err = m.LogSnapshot(context.Background(), "other"); err == nil {
				t.Fatal("arbitrary container accepted")
			}
		})
	}
}

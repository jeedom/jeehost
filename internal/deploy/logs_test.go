package deploy

import (
	"context"
	"errors"
	"testing"

	"github.com/jeedom/jeehost/internal/lock"
	"github.com/jeedom/jeehost/internal/logs"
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
	for _, source := range []string{"jeedom", "service"} {
		t.Run(source, func(t *testing.T) {
			var m *Manager
			var e *logEngine
			var corrupt func()
			var read func() (logs.Snapshot, error)
			if source == "jeedom" {
				manager, f := fixture(t)
				m = manager
				run(t, m)
				e = &logEngine{Engine: f}
				corrupt = func() { f.container.Config.Labels["io.jeehost.installation"] = "foreign"; f.container.ID = "foreign" }
				read = func() (logs.Snapshot, error) { return m.LogSnapshot(t.Context(), "jeedom") }
			} else {
				manager, f, d := catalogFixture(t)
				m = manager
				if err := runCatalog(m, d, "install", ServiceRequest{}); err != nil {
					t.Fatal(err)
				}
				e = &logEngine{Engine: f}
				corrupt = func() {
					c := f.members["jeehost-stack-app"]
					c.Config.Labels = nil
					f.members["jeehost-stack-app"] = c
				}
				read = func() (logs.Snapshot, error) { return m.ServiceLogSnapshot(t.Context(), d.ID, "app") }
			}
			m.Engine = func() (Engine, error) { return e, nil }
			out, err := read()
			if err != nil || out.Logs != "container output" || e.calls != 1 || e.lastID == "" {
				t.Fatal(out, err, e.calls)
			}
			l, err := lock.Acquire(m.Tasks.LockPath)
			if err != nil {
				t.Fatal(err)
			}
			_, err = read()
			l.Close()
			if !errors.Is(err, lock.ErrBusy) || e.calls != 1 {
				t.Fatal("read did not exclude mutation", err)
			}
			corrupt()
			if _, err = read(); err == nil || e.calls != 1 {
				t.Fatal("foreign logs exposed", err)
			}
			if _, err = m.LogSnapshot(context.Background(), "other"); err == nil {
				t.Fatal("arbitrary container accepted")
			}
		})
	}
}

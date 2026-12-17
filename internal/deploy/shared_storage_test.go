package deploy

import (
	"context"
	"errors"
	"testing"

	"github.com/jeedom/jeehost/internal/docker"
)

func TestJeedomOperationsAllowSharedData(t *testing.T) {
	for _, sharing := range []string{"html-volume", "sql-volume", "bind", "bind-parent", "bind-child", "host-root"} {
		for _, operation := range []string{"start", "restart", "recover", "boot", "verify", "image", "reset"} {
			t.Run(sharing+"/"+operation, func(t *testing.T) {
				m, f, now := legacySupervised(t)
				for _, name := range []string{HTMLVolume, SQLVolume} {
					v := f.volumes[name]
					v.Mountpoint = "/var/lib/docker/volumes/" + name + "/_data"
					f.volumes[name] = v
				}
				mount := docker.Mount{Type: "bind", Source: f.volumes[SQLVolume].Mountpoint, Destination: "/shared", RW: true}
				switch sharing {
				case "html-volume":
					mount.Type, mount.Name = "volume", HTMLVolume
				case "sql-volume":
					mount.Type, mount.Name = "volume", SQLVolume
				case "bind-parent":
					mount.Source = "/var/lib/docker"
				case "bind-child":
					mount.Source += "/mysql"
				case "host-root":
					mount.Source, mount.Destination = "/", "/host"
				}
				other := docker.Container{ID: "other", Name: "/other", Mounts: []docker.Mount{mount}}
				other.State.Running = true
				f.others = []docker.Container{other}
				switch operation {
				case "start":
					stoppedAfterBoot(f)
					action(t, m, "start", "")
				case "restart":
					action(t, m, "restart", "")
				case "recover":
					stoppedAfterBoot(f)
					confirm(t, m, now)
				case "boot":
					stoppedAfterBoot(f)
					nextBoot(m, 1)
					tick(t, m)
				case "verify":
					run(t, m)
				case "image":
					newRemote(f)
					if err := imageTask(m, false); err != nil {
						t.Fatal(err)
					}
				case "reset":
					_, err := m.ResetRun(context.Background(), ResetRequest{Confirm: "RESET"})
					if mount.Type == "volume" {
						// The Docker fixture, like Docker itself, refuses to remove
						// a named volume referenced by another container.
						if err == nil || err.Error() != "volume busy" || stateOf(t, m).Reset == nil || f.removes != 1 || len(f.others) != 1 {
							t.Fatal("reset did not reach Docker's native volume check", err)
						}
						return
					}
					if err != nil {
						t.Fatal(err)
					}
				}
				if !f.container.State.Running || f.container.State.Health.Status != "healthy" {
					t.Fatal("Jeedom did not become healthy")
				}
				if (operation == "start" || operation == "recover" || operation == "boot") && f.starts != 2 {
					t.Fatal("Jeedom was not started", f.starts)
				}
				if operation == "restart" && f.restarts != 1 {
					t.Fatal("Jeedom was not restarted", f.restarts)
				}
				if operation == "reset" && len(f.volumeRemoves) != 2 {
					t.Fatal("reset did not reach volume deletion")
				}
				if len(f.others) != 1 || f.others[0].ID != other.ID || !f.others[0].State.Running {
					t.Fatal("other container changed")
				}
			})
		}
	}
}

func TestResetPreservesNativeVolumeRemovalFailure(t *testing.T) {
	m, f, _ := legacySupervised(t)
	f.others = []docker.Container{{ID: "other", Mounts: []docker.Mount{{Type: "volume", Name: SQLVolume}}}}
	failure := errors.New("volume is in use")
	f.volumeRemoveErr = failure
	if _, err := m.ResetRun(context.Background(), ResetRequest{Confirm: "RESET"}); !errors.Is(err, failure) {
		t.Fatal("native Docker error lost", err)
	}
	s := stateOf(t, m)
	if s.Reset == nil || s.Mode != "maintenance" || len(f.others) != 1 {
		t.Fatal("failed reset lost its plan or changed another container")
	}
}

func TestCatalogRecreationAllowsSharedData(t *testing.T) {
	m, e, d := catalogFixture(t)
	if err := runCatalog(m, d, "install", ServiceRequest{}); err != nil {
		t.Fatal(err)
	}
	e.others = []docker.Container{{ID: "other", Mounts: []docker.Mount{{Type: "volume", Name: "jeehost-stack-data", RW: true}}}}
	if err := runCatalog(m, d, "recreate", ServiceRequest{}); err != nil {
		t.Fatal(err)
	}
	if status := m.ServiceStatus(context.Background(), d); status.Status != "running" || len(e.others) != 1 || len(e.volumeRemoves) != 0 {
		t.Fatal("shared service was not recreated with its data intact", status)
	}
}

package update

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"time"
)

const WorkerUnit = "jeehost-self-update.service"

type DetachedSystemd struct{}

func detachedArgs(id, version string) []string {
	return []string{"--unit=" + WorkerUnit, "--collect", "--quiet", "--no-ask-password", "--property=Type=exec", "--property=User=root", "--property=UMask=0077",
		"--property=RuntimeMaxSec=8min", "--property=TimeoutStopSec=70s", "--property=StandardOutput=journal", "--property=StandardError=journal",
		"--", BinaryPath, "_update-worker", "--request-id", id, "--expected-version", version}
}

func (DetachedSystemd) Launch(ctx context.Context, id, version string) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := exec.CommandContext(ctx, "systemd-run", detachedArgs(id, version)...).Run(); err != nil {
		return errors.New("impossible de lancer le processus de mise à jour ; consultez journalctl -u jeehost-self-update.service")
	}
	return nil
}

func (DetachedSystemd) Busy(ctx context.Context) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "systemctl", "show", WorkerUnit, "--property=LoadState", "--property=ActiveState").Output()
	values := map[string]string{}
	for _, line := range strings.Split(string(out), "\n") {
		k, v, ok := strings.Cut(line, "=")
		if ok {
			values[k] = v
		}
	}
	if values["LoadState"] == "not-found" {
		return false, nil
	}
	if err != nil {
		return false, errors.New("état du processus de mise à jour inaccessible")
	}
	switch values["ActiveState"] {
	case "active", "activating", "deactivating", "reloading":
		return true, nil
	case "inactive", "failed":
		return false, nil
	default:
		return false, errors.New("état du processus de mise à jour inconnu")
	}
}

package update

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os/exec"
	"time"

	"github.com/jeedom/jeehost/internal/config"
	"github.com/jeedom/jeehost/internal/service"
)

type Systemd struct{}

func (Systemd) Active(ctx context.Context) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "systemctl", "is-active", "--quiet", "jeehost.service")
	if err := cmd.Run(); err != nil {
		var status *exec.ExitError
		if errors.As(err, &status) && status.ExitCode() == 3 {
			return false, nil
		}
		return false, errors.New("impossible de déterminer l'état du service Jeehost")
	}
	return true, nil
}

func (Systemd) Restart(ctx context.Context) error {
	return service.RestartUnit(ctx)
}

func (Systemd) Version(ctx context.Context) (string, error) {
	client := service.ControlClient(config.DefaultRuntimeDir, 5*time.Second)
	defer client.CloseIdleConnections()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://localhost/api/v1/status", nil)
	r, err := client.Do(req)
	if err != nil {
		return "", errors.New("statut du service Jeehost inaccessible")
	}
	defer r.Body.Close()
	var s struct {
		Version string `json:"version"`
	}
	if r.StatusCode != 200 || json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&s) != nil || s.Version == "" {
		return "", errors.New("version du service Jeehost illisible")
	}
	return s.Version, nil
}

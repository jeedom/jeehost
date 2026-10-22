package update

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/jeedom/jeego/internal/config"
	"github.com/jeedom/jeego/internal/service"
)

type Systemd struct{}

func (Systemd) Active(ctx context.Context) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "systemctl", "is-active", "--quiet", "jeego.service")
	if err := cmd.Run(); err != nil {
		var status *exec.ExitError
		if errors.As(err, &status) && status.ExitCode() == 3 {
			return false, nil
		}
		return false, errors.New("impossible de déterminer l'état du service Jeego")
	}
	return true, nil
}

func (Systemd) Restart(ctx context.Context) error {
	return service.RunCommand(ctx, "systemctl", "restart", "jeego.service")
}

func (Systemd) Version(ctx context.Context) (string, error) {
	tr := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", filepath.Join(config.DefaultRuntimeDir, "control.sock"))
	}}
	defer tr.CloseIdleConnections()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://localhost/api/v1/status", nil)
	r, err := (&http.Client{Transport: tr, Timeout: 5 * time.Second}).Do(req)
	if err != nil {
		return "", errors.New("statut du service Jeego inaccessible")
	}
	defer r.Body.Close()
	var s struct {
		Version string `json:"version"`
	}
	if r.StatusCode != 200 || json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&s) != nil || s.Version == "" {
		return "", errors.New("version du service Jeego illisible")
	}
	return s.Version, nil
}

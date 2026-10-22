package deploy

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"
	"syscall"
	"time"

	"github.com/jeedom/jeego/internal/docker"
)

type Report struct {
	Enabled         bool      `json:"enabled"`
	Reason          string    `json:"reason,omitempty"`
	Settings        Settings  `json:"settings"`
	State           *State    `json:"state,omitempty"`
	ContainerStatus string    `json:"container_status"`
	Health          string    `json:"health,omitempty"`
	Error           string    `json:"error,omitempty"`
	CheckedAt       time.Time `json:"checked_at"`
}

func (m *Manager) Observe(ctx context.Context) Report {
	r := Report{Enabled: m.Reason == "", Reason: m.Reason, ContainerStatus: "not-installed", CheckedAt: time.Now().UTC()}
	settings, e := LoadSettings(m.SettingsPath)
	r.Settings = settings
	if e != nil {
		r.Enabled = false
		r.Error = "Configuration Jeedom invalide ; fichier conservé"
		return r
	}
	state, e := LoadState(m.StatePath)
	if errors.Is(e, os.ErrNotExist) {
		return r
	}
	if e != nil {
		r.Enabled = false
		r.Error = e.Error()
		return r
	}
	r.State = &state
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	engine, e := m.Engine()
	if e != nil {
		r.ContainerStatus = "unavailable"
		r.Error = e.Error()
		return r
	}
	defer engine.Close()
	if _, e = engine.Negotiate(ctx); e != nil {
		r.ContainerStatus = "unavailable"
		r.Error = e.Error()
		return r
	}
	container, e := engine.Container(ctx, ContainerName)
	if errors.Is(e, docker.ErrNotFound) {
		r.ContainerStatus = "missing"
		return r
	}
	if e != nil {
		r.ContainerStatus = "unavailable"
		r.Error = e.Error()
		return r
	}
	if e = m.validateContainer(container, state); e != nil {
		r.ContainerStatus = "conflict"
		r.Enabled = false
		r.Error = e.Error()
		return r
	}
	r.ContainerStatus = container.State.Status
	r.Health = container.State.Health.Status
	return r
}

// Optional credentials for a private registry, read on the host only. No Docker
// CLI config, helpers or credentials are exposed to the browser or task logs.
func RegistryAuth(path string) (string, error) {
	fd, e := syscall.Open(path, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if errors.Is(e, os.ErrNotExist) {
		return "", nil
	}
	if e != nil {
		return "", errors.New("identifiants du registre inaccessibles")
	}
	f := os.NewFile(uintptr(fd), path)
	defer f.Close()
	info, e := f.Stat()
	if e != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() > 16384 {
		return "", errors.New("identifiants du registre : fichier régulier privé 0600 requis")
	}
	var auth struct {
		Username string `json:"username"`
		Password string `json:"password"`
		Server   string `json:"serveraddress"`
	}
	dec := json.NewDecoder(io.LimitReader(f, 16385))
	dec.DisallowUnknownFields()
	if dec.Decode(&auth) != nil || !errors.Is(dec.Decode(new(any)), io.EOF) || auth.Username == "" || auth.Password == "" || auth.Server == "" || strings.ContainsAny(auth.Server, "/\r\n") {
		return "", errors.New("format des identifiants du registre invalide")
	}
	b, _ := json.Marshal(auth)
	return base64.URLEncoding.EncodeToString(b), nil
}

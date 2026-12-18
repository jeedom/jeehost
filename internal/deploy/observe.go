package deploy

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"os"
	"regexp"
	"strings"
	"syscall"
	"time"

	"github.com/jeedom/jeehost/internal/docker"
)

type Report struct {
	SupervisionError string               `json:"supervision_error,omitempty"`
	CoreVersion      string               `json:"core_version,omitempty"`
	CoreVersionError string               `json:"core_version_error,omitempty"`
	ImageVersion     string               `json:"image_version,omitempty"`
	Enabled          bool                 `json:"enabled"`
	Reason           string               `json:"reason,omitempty"`
	Settings         Settings             `json:"settings"`
	State            *State               `json:"state,omitempty"`
	ContainerStatus  string               `json:"container_status"`
	Health           string               `json:"health,omitempty"`
	InstanceStatus   string               `json:"instance_status"`
	RestartPolicy    docker.RestartPolicy `json:"restart_policy"`
	ExitCode         int                  `json:"exit_code"`
	StartedAt        time.Time            `json:"container_started_at"`
	Error            string               `json:"error,omitempty"`
	CheckedAt        time.Time            `json:"checked_at"`
	Disk             *DiskResources       `json:"disk,omitempty"`
	Resources        *docker.Resources    `json:"resources,omitempty"`
	ResourcesError   string               `json:"resources_error,omitempty"`
}

var imageVersionPattern = regexp.MustCompile(`^[0-9]{4}\.(0[1-9]|1[0-2])\.[1-9][0-9]*$`)

func (m *Manager) Observe(ctx context.Context) Report {
	return m.observe(ctx, true)
}

// ObserveHealth skips disk, stats and Core version reads between telemetry samples.
func (m *Manager) ObserveHealth(ctx context.Context) Report {
	return m.observe(ctx, false)
}

func (m *Manager) observe(ctx context.Context, details bool) (r Report) {
	r = Report{SupervisionError: m.SupervisionError(), Enabled: m.Reason == "", Reason: m.Reason, ContainerStatus: "not-installed", CheckedAt: m.Now()}
	defer func() { r.InstanceStatus = instanceStatus(r) }()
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
	if details {
		r.Disk = m.volumeResources(state.ID, map[string]string{state.Resources.HTML: "html", state.Resources.SQL: "mysql"})
	}
	coreContext := ctx
	// La lecture de version réutilise le client négocié et le conteneur déjà
	// lus ; elle revalide l'état, le volume et le conteneur sous verrou partagé.
	var core observedJeedom
	defer func() {
		if core.engine != nil {
			defer core.engine.Close()
		}
		if !details {
			return
		}
		if r.ContainerStatus == "conflict" || r.ContainerStatus == "unavailable" {
			r.Disk = nil
			r.CoreVersionError = "Version du Core indisponible"
			return
		}
		r.CoreVersion, e = m.installedCore(coreContext, &core)
		if e != nil {
			r.CoreVersionError = e.Error()
		}
	}()
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	engine, _, e := m.connectEngine(ctx)
	if e != nil {
		r.ContainerStatus = "unavailable"
		r.Error = e.Error()
		return r
	}
	core.engine = engine
	container, e := state.container(ctx, engine)
	if errors.Is(e, docker.ErrNotFound) {
		r.ContainerStatus = "missing"
		return r
	}
	if e != nil {
		r.ContainerStatus = "unavailable"
		r.Error = e.Error()
		return r
	}
	core.container = &container
	observed := state
	if state.ImageChange != nil && state.ImageChange.hasCandidate() {
		observed = replacementState(state)
	}
	if state.Reset != nil && (state.Reset.Phase == "creating" || state.Reset.Phase == "created" || state.Reset.Phase == "started" || state.Reset.Phase == "stopping") {
		observed = resetState(state)
	}
	if e = m.validateContainer(container, observed); e != nil {
		r.ContainerStatus = "conflict"
		r.Enabled = false
		r.Error = e.Error()
		return r
	}
	// Docker carries image labels onto the container, even when it was installed via latest.
	if version := container.Config.Labels["org.opencontainers.image.version"]; observed.PinnedImage == state.PinnedImage && imageVersionPattern.MatchString(version) {
		r.ImageVersion = version
	}
	r.ContainerStatus = container.State.Status
	r.Health = container.State.Health.Status
	r.RestartPolicy = container.HostConfig.RestartPolicy
	r.ExitCode = container.State.ExitCode
	r.StartedAt = container.State.StartedAt
	if container.State.Paused {
		r.ContainerStatus = "paused"
	}
	if container.State.Restarting {
		r.ContainerStatus = "restarting"
	}
	if details && container.State.Running && !container.State.Restarting && !container.State.Paused {
		resources, err := engine.Stats(ctx, container.ID)
		if err != nil {
			r.ResourcesError = "Mesures CPU/RAM temporairement indisponibles"
		} else {
			r.Resources = &resources
		}
	}
	return r
}

func instanceStatus(r Report) string {
	switch r.ContainerStatus {
	case "not-installed":
		return "absent"
	case "missing", "unavailable", "conflict", "dead", "paused":
		return "error"
	case "created", "exited":
		return "stopped"
	case "restarting":
		return "starting"
	case "running":
		if r.Health == "healthy" {
			return "healthy"
		}
		if r.State != nil {
			var c docker.Container
			c.State.Running = true
			c.State.StartedAt = r.StartedAt
			if inGrace(c, *r.State, r.CheckedAt) {
				return "starting"
			}
		}
		if r.Health == "unhealthy" || r.Health == "starting" {
			return "degraded"
		}
	}
	return "error"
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

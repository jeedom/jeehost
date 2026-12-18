package deploy

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/jeedom/jeehost/internal/atomicfile"
	"github.com/jeedom/jeehost/internal/docker"
	"github.com/jeedom/jeehost/internal/luna"
	"github.com/jeedom/jeehost/internal/network"
	"github.com/jeedom/jeehost/internal/provision"
	"github.com/jeedom/jeehost/internal/tasks"
)

type Engine interface {
	Negotiate(context.Context) (docker.Version, error)
	Info(context.Context) (docker.Info, error)
	Resolve(context.Context, string) (docker.Distribution, error)
	ResolvePlatform(context.Context, string, string) (docker.Manifest, error)
	Pull(context.Context, string, string, func(string) error) error
	PullInstall(context.Context, string, string, func(string, int) error) error
	InspectImage(context.Context, string) (docker.Image, error)
	Volume(context.Context, string) (docker.Volume, error)
	CreateVolume(context.Context, string, map[string]string) error
	RemoveVolume(context.Context, string) error
	Container(context.Context, string) (docker.Container, error)
	Stats(context.Context, string) (docker.Resources, error)
	Containers(context.Context) ([]docker.Container, error)
	CreateContainer(context.Context, string, docker.Create) (string, error)
	Start(context.Context, string) error
	Stop(context.Context, string) error
	RemoveContainer(context.Context, string) error
	Restart(context.Context, string) error
	SetRestartPolicy(context.Context, string, docker.RestartPolicy) error
	Close()
}
type Manager struct {
	observations                          *sync.Map
	Tasks                                 *tasks.Manager
	SettingsPath, StatePath, Reason, Arch string
	Engine                                func() (Engine, error)
	EnsureDocker                          func(context.Context, func(string) error) error
	CheckSpace                            func(string) error
	CheckPort                             func() error
	ExtraBinds                            []string
	PollInterval                          time.Duration
	Now                                   func() time.Time
	StartDocker                           func(context.Context) error
	HostMaintenance                       provision.Maintainer
	BootID                                func() (string, error)
	APIURL                                string
	ServiceCatalogPath                    string
	CheckServicePorts                     func(ServicePlan, map[string]docker.Container) error
	ComposeRun                            func(context.Context, string, ...string) ([]byte, error)
	DiskSamplingInterval                  func() time.Duration
	DiskSamplingWake                      <-chan struct{}
	Diagnostic                            func(string)
	ImageUpdatesReady                     func() bool
	automaticImages                       map[string]docker.Manifest
	installUplink                         func(context.Context) (bool, error)
	supervision                           *supervisionStatus
	disk                                  *diskSampler
}

func New(m *tasks.Manager, reason string) *Manager {
	stats := &docker.StatsHistory{}
	binds := []string{"/dev:/dev:rw"}
	if _, e := os.Stat("/run/udev"); e == nil {
		binds = append(binds, "/run/udev:/run/udev:ro")
	}
	manager := &Manager{observations: &sync.Map{}, ServiceCatalogPath: ServiceCatalogDir, supervision: &supervisionStatus{}, disk: &diskSampler{}, Tasks: m, SettingsPath: SettingsPath, StatePath: filepath.Join(filepath.Dir(m.Dir), "deployment.json"), Reason: reason, Arch: runtime.GOARCH,
		Engine: func() (Engine, error) {
			auth, e := RegistryAuth(RegistryAuthPath)
			if e != nil {
				return nil, e
			}
			c := docker.New("/var/run/docker.sock")
			c.Auth = auth
			c.StatsHistory = stats
			return c, nil
		}, EnsureDocker: provision.Default().Ensure, CheckSpace: checkSpace, CheckPort: checkPort, ExtraBinds: binds, PollInterval: 2 * time.Second, Now: func() time.Time { return time.Now().UTC() }, StartDocker: startDocker, BootID: currentBootID}
	if luna.DefaultButton().NativeBoard() {
		manager.installUplink = network.New(m).LocalUplink
	}
	return manager
}

// On a freshly flashed Luna, carrier can come up before DNS and chrony are ready.
// Keep the same install task while retrying only the read-only manifest lookup.
func (m *Manager) resolveInstallManifest(ctx context.Context, engine Engine, image string) (docker.Distribution, error) {
	manifest, err := engine.Resolve(ctx, image)
	for _, delay := range [...]time.Duration{2 * time.Second, 4 * time.Second, 8 * time.Second, 16 * time.Second} {
		if m.installUplink == nil || !(errors.Is(err, docker.ErrRegistryDNS) || errors.Is(err, docker.ErrRegistryCertificateNotYetValid)) {
			break
		}
		select {
		case <-ctx.Done():
			return docker.Distribution{}, ctx.Err()
		case <-time.After(delay):
		}
		linkCtx, cancel := context.WithTimeout(ctx, time.Second)
		online, linkErr := m.installUplink(linkCtx)
		cancel()
		if !online && linkErr == nil {
			break
		}
		manifest, err = engine.Resolve(ctx, image)
	}
	return manifest, err
}

// connectEngine negotiates before handing ownership to the caller. Failed
// negotiations close the client here; successful callers must defer Close.
func (m *Manager) connectEngine(ctx context.Context) (Engine, docker.Version, error) {
	engine, err := m.Engine()
	if err != nil {
		return nil, docker.Version{}, err
	}
	version, err := engine.Negotiate(ctx)
	if err != nil {
		engine.Close()
		return nil, docker.Version{}, err
	}
	return engine, version, nil
}

func checkSpace(path string) error {
	var s syscall.Statfs_t
	if e := syscall.Statfs(path, &s); e != nil {
		return e
	}
	if s.Bavail*uint64(s.Bsize) < 2<<30 {
		return errors.New("au moins 2 Gio disponibles requis sur le disque Docker")
	}
	return nil
}
func checkPort() error {
	l, e := net.Listen("tcp", ":80")
	if e != nil {
		return errors.New("port HTTP 80 déjà occupé ; aucun service existant n'est arrêté")
	}
	return l.Close()
}
func (m *Manager) Run(ctx context.Context, requested *Settings) (tasks.Task, error) {
	if e := m.Tasks.Recover(); e != nil {
		return tasks.Task{}, e
	}
	return m.Tasks.Run(ctx, "install-full", m.Work(requested))
}
func (m *Manager) Work(requested *Settings) tasks.Work {
	return func(ctx context.Context, p *tasks.Progress) error {
		if m.Reason != "" {
			return errors.New(m.Reason)
		}
		ctx, cancel := context.WithTimeout(ctx, 60*time.Minute)
		defer cancel()
		settings, e := LoadSettings(m.SettingsPath)
		if e != nil {
			return fmt.Errorf("configuration Jeedom conservée : %w", e)
		}
		if requested != nil {
			settings = *requested
		}
		if e = settings.Validate(); e != nil {
			return e
		}
		state, e := LoadState(m.StatePath)
		fresh := errors.Is(e, os.ErrNotExist)
		if fresh {
			state.Resources = defaultResources()
		}
		if e != nil && !fresh {
			return e
		}
		if state.ImageChange != nil || state.HostChange != nil || state.Reset != nil {
			return errors.New("opération en attente ; reprenez d'abord le reset ou la maintenance image/hôte")
		}
		if !fresh && (state.Settings.Image != settings.Image || state.Settings.Timezone != settings.Timezone || state.Settings.SchemaVersion != settings.SchemaVersion) {
			return errors.New("configuration différente de l'installation enregistrée ; install full ne remplace pas une image ou un fuseau existant")
		}
		if !fresh {
			state.Settings.HealthTimeout = settings.HealthTimeout
		}
		if e = p.Step("Contrôle de l'hôte et du moteur Docker local"); e != nil {
			return e
		}
		engine, version, e := m.connectEngine(ctx)
		if e != nil {
			return fmt.Errorf("Docker indisponible : installez-le ou démarrez-le depuis Services : %w", e)
		}
		defer engine.Close()
		if e = p.Step("Docker " + version.Version + " ; API négociée"); e != nil {
			return e
		}
		info, e := engine.Info(ctx)
		if e != nil {
			return e
		}
		if version.Arch != m.Arch {
			return errors.New("architecture du moteur différente de l’hôte Jeehost")
		}
		if info.OSType != "linux" {
			return errors.New("moteur Docker Linux requis")
		}
		for _, option := range info.SecurityOptions {
			if strings.Contains(option, "rootless") {
				return errors.New("Docker rootless ne permet pas le contrat matériel prévu")
			}
		}
		// A foreign resource with the reserved name blocks even the first pull.
		container, containerErr := state.container(ctx, engine)
		if containerErr != nil && !errors.Is(containerErr, docker.ErrNotFound) {
			return containerErr
		}
		if containerErr == nil && (fresh || !owned(container.Config.Labels, state.ID, "jeedom")) {
			return conflict("conteneur", state.Resources.Container)
		}
		for _, name := range []string{state.Resources.HTML, state.Resources.SQL} {
			v, e := engine.Volume(ctx, name)
			if e != nil && !errors.Is(e, docker.ErrNotFound) {
				return e
			}
			if e == nil && (fresh || !owned(v.Labels, state.ID, state.Resources.volumeRole(name))) {
				return conflict("volume", name)
			}
		}
		if fresh {
			if e = m.CheckPort(); e != nil {
				return e
			}
			if e = m.CheckSpace(info.DockerRootDir); e != nil {
				return e
			}
			if e = p.Step("Résolution du manifeste pour linux/" + m.Arch); e != nil {
				return e
			}
			manifest, e := m.resolveInstallManifest(ctx, engine, settings.Image)
			if e != nil {
				return e
			}
			supported := false
			for _, platform := range manifest.Platforms {
				if platform.OS == "linux" && platform.Architecture == m.Arch {
					supported = true
				}
			}
			if !supported {
				return fmt.Errorf("l'image %s ne publie pas linux/%s ; aucun volume Jeedom créé", settings.Image, m.Arch)
			}
			if !digestPattern.MatchString(manifest.Descriptor.Digest) {
				return errors.New("digest de manifeste Docker invalide")
			}
			pinned := Repository(settings.Image) + "@" + manifest.Descriptor.Digest
			id, e := newID()
			if e != nil {
				return e
			}
			state = State{SchemaVersion: 2, Resources: state.Resources, ID: id, Settings: settings, Phase: "planned", PinnedImage: pinned, Mode: "auto", Desired: "running"}
			if e = atomicfile.WriteJSON(m.SettingsPath, settings); e != nil {
				return e
			}
			if e = SaveState(m.StatePath, state); e != nil {
				return e
			}
		}
		image, e := engine.InspectImage(ctx, state.localImageReference())
		if errors.Is(e, docker.ErrNotFound) {
			if state.Phase != "planned" {
				return errors.New("image locale déployée manquante ; restauration explicite nécessaire")
			}
			if e = m.CheckSpace(info.DockerRootDir); e != nil {
				return e
			}
			if e = p.ImagePull("Téléchargement de l'image épinglée "+state.PinnedImage, 0); e != nil {
				return e
			}
			if e = engine.PullInstall(ctx, state.PinnedImage, m.Arch, p.ImagePull); e != nil {
				return e
			}
			image, e = engine.InspectImage(ctx, state.PinnedImage)
		}
		if e != nil {
			return e
		}
		if image.Os != "linux" || image.Architecture != m.Arch || !digestPattern.MatchString(image.ID) {
			return errors.New("image locale incompatible avec la plateforme")
		}
		if !hasHealthcheck(image) {
			return errors.New("l'image doit fournir un véritable HEALTHCHECK Jeedom")
		}
		if state.ImageID != "" && state.ImageID != image.ID {
			return errors.New("identité de l'image locale différente du plan")
		}
		state.ImageID = image.ID
		if e = SaveState(m.StatePath, state); e != nil {
			return e
		}
		if e = p.Step("Vérification des deux volumes persistants et de leur propriétaire"); e != nil {
			return e
		}
		if e = ensureJeedomVolumes(ctx, engine, state, state.Phase == "planned"); e != nil {
			return e
		}
		if e = m.checkStorage(ctx, engine, state); e != nil {
			return e
		}
		if state.Phase == "planned" {
			state.Phase = "volumes-ready"
			if e = SaveState(m.StatePath, state); e != nil {
				return e
			}
		}
		if errors.Is(containerErr, docker.ErrNotFound) {
			if state.ContainerID != "" {
				return errors.New("conteneur enregistré manquant ; aucune recréation automatique en 0.2")
			}
			if e = p.Step("Création du conteneur Jeedom avec réseau host et stockages persistants"); e != nil {
				return e
			}
			id, e := m.createJeedom(ctx, engine, state)
			if e != nil {
				return e
			}
			if id == "" {
				return errors.New("identifiant du conteneur créé absent")
			}
			container, e = state.container(ctx, engine)
			if e != nil {
				return e
			}
			if container.ID != id {
				return errors.New("identité du conteneur créé incohérente")
			}
		}
		if e = m.validateContainer(container, state); e != nil {
			return e
		}
		if e = m.syncPolicy(ctx, engine, container, state); e != nil {
			return e
		}
		state.ContainerID = container.ID
		state.Resources.Container = strings.TrimPrefix(container.Name, "/")
		if state.Phase != "ready" {
			state.Phase = "created"
		}
		if e = SaveState(m.StatePath, state); e != nil {
			return e
		}
		if state.Desired == "stopped" || state.Mode == "maintenance" {
			return p.Step("Installation retrouvée ; état souhaité et mode conservés sans démarrage")
		}
		if !container.State.Running {
			if e = m.CheckPort(); e != nil {
				return e
			}
			if e = p.Step("Démarrage de Jeedom ; attente de l'initialisation HTML et MariaDB"); e != nil {
				return e
			}
			state.Recovery.GraceUntil = m.Now().Add(time.Duration(settings.HealthTimeout) * time.Second)
			if e = SaveState(m.StatePath, state); e != nil {
				return e
			}
			if e = engine.Start(ctx, container.ID); e != nil {
				return e
			}
		}
		healthCtx, healthCancel := context.WithTimeout(ctx, time.Duration(settings.HealthTimeout)*time.Second)
		defer healthCancel()
		if e = p.Step("Attente du contrôle de santé Jeedom (délai maximal " + fmt.Sprint(settings.HealthTimeout) + " s)"); e != nil {
			return e
		}
		for {
			current, e := state.container(healthCtx, engine)
			if e != nil {
				return e
			}
			if e = m.validateContainer(current, state); e != nil {
				return e
			}
			if !current.State.Running {
				return errors.New("Jeedom s'est arrêté pendant l'initialisation ; données conservées, consultez docker logs " + state.Resources.Container)
			}
			switch current.State.Health.Status {
			case "healthy":
				now := m.Now()
				if state.InstalledAt == nil {
					state.InstalledAt = &now
				}
				state.Phase = "ready"
				if e = SaveState(m.StatePath, state); e != nil {
					return e
				}
				if e = m.seedBoot(state); e != nil {
					return e
				}
				return p.Step("Jeedom sain ; installation terminée, données et digest enregistrés")
			case "unhealthy":
				return errors.New("contrôle de santé Jeedom en échec ; données conservées, consultez docker logs " + state.Resources.Container)
			case "starting":
			default:
				return errors.New("état de santé Jeedom absent ou inconnu")
			}
			select {
			case <-healthCtx.Done():
				return errors.New("Jeedom n'est pas devenu sain dans le délai prévu ; données conservées, relancez l'installation après diagnostic")
			case <-time.After(m.PollInterval):
			}
		}
	}
}

// hasHealthcheck refuse une image sans HEALTHCHECK ou qui le désactive.
func hasHealthcheck(image docker.Image) bool {
	test := image.Config.Healthcheck.Test
	return len(test) > 0 && test[0] != "NONE"
}

// ensureJeedomVolumes crée uniquement les volumes absents, avec les labels de
// l'instance, puis revalide chaque volume (créé ou existant). Un volume absent
// hors d'une phase de création autorisée exige une intervention explicite.
func ensureJeedomVolumes(ctx context.Context, e Engine, s State, create bool) error {
	for _, name := range []string{s.Resources.HTML, s.Resources.SQL} {
		v, err := e.Volume(ctx, name)
		if errors.Is(err, docker.ErrNotFound) {
			if !create {
				return fmt.Errorf("volume %s manquant après préparation ; restaurez les données avant de continuer", name)
			}
			if err = e.CreateVolume(ctx, name, labels(s.ID, s.Resources.volumeRole(name))); err != nil {
				return err
			}
			v, err = e.Volume(ctx, name)
		}
		if err != nil {
			return err
		}
		if err = s.validateVolume(v, name); err != nil {
			return err
		}
	}
	return nil
}

// jeedomRemoval décrit les contrôles et la persistance propres à l'appelant
// (remplacement d'image ou reset) autour d'une même séquence d'arrêt/suppression.
type jeedomRemoval struct {
	resumed          bool
	storage          func() error
	step, notStopped string
	removing         func() error
}

// stopAndRemoveJeedom arrête proprement puis supprime le conteneur Jeedom
// reconnu. La phase de suppression est persistée par removing avant le DELETE ;
// resumed accepte un conteneur déjà absent lorsque cette phase était enregistrée.
func (m *Manager) stopAndRemoveJeedom(ctx context.Context, e Engine, s State, r jeedomRemoval, p *tasks.Progress) error {
	c, err := s.container(ctx, e)
	if errors.Is(err, docker.ErrNotFound) && r.resumed {
		// Le DELETE précédent a pu réussir avant l'enregistrement de son résultat.
		return nil
	}
	if err != nil {
		return err
	}
	if err = m.validateContainer(c, s); err != nil {
		return err
	}
	if err = r.storage(); err != nil {
		return err
	}
	if c.State.Paused {
		return errors.New("conteneur en pause ; arrêt propre impossible")
	}
	if err = m.syncPolicy(ctx, e, c, s); err != nil {
		return err
	}
	if err = p.Step(r.step); err != nil {
		return err
	}
	if c.State.Running || c.State.Restarting {
		if err = e.Stop(ctx, c.ID); err != nil {
			return err
		}
	}
	c, err = s.container(ctx, e)
	if err != nil {
		return err
	}
	if err = m.validateContainer(c, s); err != nil {
		return err
	}
	if c.State.Running || c.State.Restarting {
		return errors.New(r.notStopped)
	}
	if err = r.removing(); err != nil {
		return err
	}
	return e.RemoveContainer(ctx, c.ID)
}

// removeJeedomVolumes efface HTML puis SQL, une phase persistée par volume.
// Chaque volume est revalidé avec l'identité de l'instance avant suppression.
type jeedomVolumesRemoval struct {
	state         State
	phase         *string
	save          func() error
	guard         func() error
	step, refused string
}

func (m *Manager) removeJeedomVolumes(ctx context.Context, e Engine, r jeedomVolumesRemoval, p *tasks.Progress) error {
	for _, step := range []struct{ phase, volume, next string }{{"removing-html", r.state.Resources.HTML, "removing-sql"}, {"removing-sql", r.state.Resources.SQL, "creating"}} {
		if *r.phase != step.phase {
			continue
		}
		if r.guard != nil {
			if err := r.guard(); err != nil {
				return err
			}
		}
		if _, err := r.state.container(ctx, e); !errors.Is(err, docker.ErrNotFound) {
			return errors.New(r.refused)
		}
		if err := m.resetStorage(ctx, e, r.state, true); err != nil {
			return err
		}
		if err := p.Step(r.step + step.volume); err != nil {
			return err
		}
		if v, err := e.Volume(ctx, step.volume); err == nil {
			if err = r.state.validateVolume(v, step.volume); err != nil {
				return err
			}
			if err = e.RemoveVolume(ctx, step.volume); err != nil {
				return err
			}
		} else if !errors.Is(err, docker.ErrNotFound) {
			return err
		}
		*r.phase = step.next
		if err := r.save(); err != nil {
			return err
		}
	}
	return nil
}

func (r JeedomResources) volumeRole(name string) string {
	if name == r.HTML {
		return "html"
	}
	return "mysql"
}
func (m *Manager) spec(s State) docker.Create {
	var c docker.Create
	c.Image = s.localImageReference()
	c.Env = []string{"TZ=" + s.Settings.Timezone}
	c.Labels = labels(s.ID, "jeedom")
	c.StopTimeout = 90
	c.HostConfig.NetworkMode = "host"
	c.HostConfig.Privileged = true
	c.HostConfig.Binds = m.ExtraBinds
	c.HostConfig.RestartPolicy = restartPolicy(s)
	c.HostConfig.LogConfig = docker.DefaultLogConfig()
	for _, v := range []struct{ name, target string }{{s.Resources.HTML, "/var/www/html"}, {s.Resources.SQL, "/var/lib/mysql"}} {
		mount := docker.VolumeMount{Type: "volume", Source: v.name, Target: v.target}
		mount.VolumeOptions = &docker.VolumeOptions{NoCopy: true}
		c.HostConfig.Mounts = append(c.HostConfig.Mounts, mount)
	}
	return c
}
func (m *Manager) validateContainer(c docker.Container, s State) error {
	if !owned(c.Config.Labels, s.ID, "jeedom") || !matchesContainer(c, s.Resources.Container, s.ContainerID) || c.Image != s.ImageID || c.Config.Image != s.localImageReference() {
		return conflict("conteneur", s.Resources.Container)
	}
	h := c.HostConfig
	// Recognize the 0.2 policy during migration and interrupted mode changes.
	policy := h.RestartPolicy
	validPolicy := (policy.Name == "unless-stopped" && policy.MaximumRetryCount == 0) || (policy.Name == "no" && policy.MaximumRetryCount == 0) || (policy.Name == "on-failure" && policy.MaximumRetryCount == DockerRetries)
	if h.NetworkMode != "host" || !h.Privileged || !validPolicy || h.LogConfig.Type != "json-file" || h.LogConfig.Config["max-size"] != "10m" || h.LogConfig.Config["max-file"] != "3" || c.Config.StopTimeout != 90 {
		return conflict("configuration du conteneur", s.Resources.Container)
	}
	tz := false
	for _, env := range c.Config.Env {
		if strings.HasPrefix(env, "TZ=") {
			tz = env == "TZ="+s.Settings.Timezone
		}
	}
	if !tz {
		return conflict("fuseau du conteneur", s.Resources.Container)
	}
	found := map[string]bool{}
	for _, mount := range c.Mounts {
		if mount.Type == "volume" {
			if !mount.RW || (mount.Name != s.Resources.HTML && mount.Name != s.Resources.SQL) {
				return conflict("stockage du conteneur", s.Resources.Container)
			}
			target := "/var/lib/mysql"
			if mount.Name == s.Resources.HTML {
				target = "/var/www/html"
			}
			if mount.Destination != target {
				return conflict("stockage du conteneur", s.Resources.Container)
			}
			found[mount.Name] = true
		}
	}
	if !found[s.Resources.HTML] || !found[s.Resources.SQL] {
		return conflict("stockage du conteneur", s.Resources.Container)
	}
	actual, expected := slices.Clone(h.Binds), slices.Clone(m.ExtraBinds)
	slices.Sort(actual)
	slices.Sort(expected)
	if !slices.Equal(actual, expected) {
		return conflict("accès aux périphériques du conteneur", s.Resources.Container)
	}
	return nil
}

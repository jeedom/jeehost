package deploy

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jeedom/jeehost/internal/atomicfile"
	"github.com/jeedom/jeehost/internal/docker"
	"github.com/jeedom/jeehost/internal/lock"
	"github.com/jeedom/jeehost/internal/logs"
	"github.com/jeedom/jeehost/internal/tasks"
)

const composeProjectLabel = "com.docker.compose.project"
const composeServiceLabel = "com.docker.compose.service"

var projectNamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,127}$`)
var externalActions = []string{"start", "stop", "restart", "remove", "recreate", "update"}

type ExternalContainer struct {
	StartedAt time.Time         `json:"-"`
	ID        string            `json:"id"`
	Name      string            `json:"name"`
	Image     string            `json:"image"`
	Status    string            `json:"status"`
	Project   string            `json:"project,omitempty"`
	ProjectID string            `json:"project_id,omitempty"`
	Service   string            `json:"service,omitempty"`
	Revision  string            `json:"revision"`
	Actions   []string          `json:"actions"`
	Reason    string            `json:"reason,omitempty"`
	Resources *docker.Resources `json:"resources,omitempty"`
	Disk      *DiskResources    `json:"-"`
}

type ExternalProject struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Revision string   `json:"revision"`
	Actions  []string `json:"actions"`
	Reason   string   `json:"reason,omitempty"`
}

type ExternalReport struct {
	Containers []ExternalContainer `json:"containers"`
	Projects   []ExternalProject   `json:"projects"`
	Error      string              `json:"error,omitempty"`
	Busy       bool                `json:"busy,omitempty"`
}

type ExternalRequest struct {
	Target   string `json:"target"`
	Revision string `json:"revision"`
	Confirm  bool   `json:"confirm"`
}

func ValidateExternalRequest(action string, r ExternalRequest) error {
	if !slices.Contains(externalActions, action) {
		return errors.New("action de conteneur inconnue")
	}
	if !containerIDPattern.MatchString(r.Target) && !(strings.HasPrefix(r.Target, "project-") && containerIDPattern.MatchString(strings.TrimPrefix(r.Target, "project-"))) {
		return errors.New("cible Docker invalide")
	}
	if !containerIDPattern.MatchString(r.Revision) {
		return errors.New("révision Docker requise")
	}
	if slices.Contains([]string{"remove", "recreate", "update"}, action) && !r.Confirm {
		return errors.New("confirmation de l’interruption requise ; volumes conservés")
	}
	return nil
}

func externalProtected(c docker.Container) bool {
	name := strings.TrimPrefix(c.Name, "/")
	return name == ContainerName || c.Config.Labels["io.jeehost.managed"] != ""
}

func externalControlled(c docker.Container) bool {
	return c.Config.Labels["com.docker.swarm.service.id"] != "" || c.Config.Labels["io.kubernetes.pod.uid"] != "" || c.Config.Labels["com.docker.compose.hook"] != "" || c.Config.Labels["com.docker.compose.relay"] == "true" || c.Config.Labels["com.docker.compose.oneoff"] == "True" || c.Config.Labels["com.docker.compose.oneoff"] == "true"
}

func projectID(name string) string {
	h := sha256.Sum256([]byte(name))
	return "project-" + hex.EncodeToString(h[:])
}

func externalRevision(items []docker.Container) string {
	items = slices.Clone(items)
	sort.Slice(items, func(i, j int) bool { return items[i].ID < items[j].ID })
	h := sha256.New()
	for _, c := range items {
		// Identity, name and Compose metadata are immutable without replacement
		// or an explicit rename. A state change does not invalidate a click.
		b, _ := json.Marshal([]any{c.ID, c.Name, c.Image, c.Config.Labels})
		_, _ = h.Write(b)
	}
	return hex.EncodeToString(h.Sum(nil))
}

type composeSource struct {
	Project, Directory string
	Files, EnvFiles    []string
}

func composeMetadata(c docker.Container) (composeSource, error) {
	l := c.Config.Labels
	s := composeSource{Project: l[composeProjectLabel], Directory: l["com.docker.compose.project.working_dir"]}
	if !projectNamePattern.MatchString(s.Project) || !filepath.IsAbs(s.Directory) {
		return s, errors.New("métadonnées Compose incomplètes")
	}
	check := func(value string, required bool) ([]string, error) {
		if value == "" {
			if required {
				return nil, errors.New("fichier Compose d’origine inconnu")
			}
			return nil, nil
		}
		files := strings.Split(value, ",")
		if len(files) > 16 {
			return nil, errors.New("trop de fichiers Compose")
		}
		for _, path := range files {
			if !filepath.IsAbs(path) || strings.ContainsAny(path, "\x00\r\n") {
				return nil, errors.New("chemin Compose invalide")
			}
		}
		return files, nil
	}
	var err error
	s.Files, err = check(l["com.docker.compose.project.config_files"], true)
	if err != nil {
		return s, err
	}
	s.EnvFiles, err = check(l["com.docker.compose.project.environment_file"], false)
	return s, err
}

func composeFor(items []docker.Container) (composeSource, error) {
	var source composeSource
	numbers := map[string]map[int]bool{}
	for i, c := range items {
		s, err := composeMetadata(c)
		if err != nil {
			return s, err
		}
		if i > 0 && (s.Project != source.Project || s.Directory != source.Directory || !slices.Equal(s.Files, source.Files) || !slices.Equal(s.EnvFiles, source.EnvFiles)) {
			return s, errors.New("fichiers d’origine différents dans ce projet Compose")
		}
		source = s
		service := c.Config.Labels[composeServiceLabel]
		number, err := strconv.Atoi(c.Config.Labels["com.docker.compose.container-number"])
		if err != nil {
			number = 1
		}
		if numbers[service] == nil {
			numbers[service] = map[int]bool{}
		}
		if number < 1 || numbers[service][number] {
			return source, errors.New("numérotation des réplicas Compose incomplète")
		}
		numbers[service][number] = true
	}
	for _, indices := range numbers {
		for i := 1; i <= len(indices); i++ {
			if !indices[i] {
				return source, errors.New("réplicas Compose manquants : utilisez le déploiement d’origine")
			}
		}
	}
	return source, nil
}

// Discovery supplies the human interface and the Core UI inventory. Both
// use ExternalWork to revalidate the revision before changing a deployment.
func (m *Manager) ObserveExternal(ctx context.Context) ExternalReport {
	r := ExternalReport{Containers: []ExternalContainer{}, Projects: []ExternalProject{}}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	l, err := lock.AcquireRead(m.Tasks.LockPath)
	if errors.Is(err, lock.ErrBusy) {
		r.Busy = true
		return r
	}
	if err != nil {
		r.Error = "Lecture des conteneurs indisponible"
		return r
	}
	defer l.Close()
	e, err := m.serviceEngine(ctx)
	if err != nil {
		r.Error = err.Error()
		return r
	}
	defer e.Close()
	items, err := e.Containers(ctx)
	if err != nil {
		r.Error = err.Error()
		return r
	}
	plan, planErr := m.loadExternalPlan()
	if planErr != nil && !errors.Is(planErr, os.ErrNotExist) {
		r.Error = "Plan de recréation invalide ; opérations suspendues"
		return r
	}
	groups := map[string][]docker.Container{}
	for _, c := range items {
		if externalProtected(c) || !containerIDPattern.MatchString(c.ID) {
			continue
		}
		if planErr == nil && (c.ID == plan.Original.ID || c.ID == plan.NewID || c.Config.Labels["io.jeehost.replacement"] == plan.Original.ID) {
			continue
		}
		entry := ExternalContainer{StartedAt: c.State.StartedAt, ID: c.ID, Name: strings.TrimPrefix(c.Name, "/"), Image: c.Config.Image, Status: c.State.Status, Project: c.Config.Labels[composeProjectLabel], Service: c.Config.Labels[composeServiceLabel], Revision: externalRevision([]docker.Container{c}), Actions: []string{"start", "stop", "restart", "remove", "recreate", "update"}}
		entry.Disk = m.externalVolumeResources(c.Mounts)
		if reference := c.Config.Labels["io.jeehost.image-reference"]; reference != "" {
			entry.Image = reference
		}
		if externalControlled(c) || c.State.Paused {
			entry.Actions = []string{}
			entry.Reason = "Géré par un autre orchestrateur ou en pause"
		}
		if entry.Project != "" {
			entry.ProjectID = projectID(entry.Project)
			groups[entry.Project] = append(groups[entry.Project], c)
		} else if entry.Service != "" && !externalControlled(c) && !c.State.Paused {
			entry.Actions = []string{"start", "stop", "restart", "remove"}
			entry.Reason = "Métadonnées Compose incomplètes : recréation indisponible"
		} else if engine, ok := e.(snapshotEngine); ok && !externalControlled(c) && !c.State.Paused {
			if !m.externalRecreatable(ctx, engine, c.ID, entry.Revision) {
				entry.Actions = []string{"start", "stop", "restart", "remove"}
				entry.Reason = "Recréation indisponible pour cette configuration"
			}
		} else {
			entry.Actions = slices.DeleteFunc(entry.Actions, func(a string) bool { return a == "recreate" || a == "update" })
		}
		r.Containers = append(r.Containers, entry)
	}
	var composeUnavailable error
	if len(groups) > 0 && m.ComposeRun == nil {
		composeUnavailable = composeAvailable(ctx)
	}
	for name, members := range groups {
		p := ExternalProject{ID: projectID(name), Name: name, Revision: externalRevision(members), Actions: []string{"start", "stop", "restart", "remove", "recreate", "update"}}
		_, err := composeFor(members)
		for _, c := range members {
			if externalControlled(c) || c.State.Paused {
				p.Actions = []string{}
				p.Reason = "Projet comprenant un conteneur géré ailleurs ou en pause"
			}
		}
		if err == nil && composeUnavailable != nil {
			err = errors.New("plugin Docker Compose indisponible sur cet hôte")
		}
		if err != nil {
			p.Actions = slices.DeleteFunc(p.Actions, func(a string) bool { return a == "recreate" || a == "update" })
			p.Reason = err.Error()
		}
		counts := map[string]int{}
		for _, c := range members {
			counts[c.Config.Labels[composeServiceLabel]]++
		}
		for i := range r.Containers {
			c := &r.Containers[i]
			if c.Project != name {
				continue
			}
			if err != nil || c.Service == "" || counts[c.Service] > 1 {
				c.Actions = slices.DeleteFunc(c.Actions, func(a string) bool { return a == "recreate" || a == "update" })
				if err != nil {
					c.Reason = err.Error()
				} else {
					c.Reason = "Recréez les réplicas depuis les actions du projet"
				}
			}
		}
		r.Projects = append(r.Projects, p)
	}
	if planErr == nil {
		r.Containers = append(r.Containers, ExternalContainer{ID: plan.Original.ID, Name: strings.TrimPrefix(plan.Original.Name, "/"), Image: plan.Original.Image, Status: "interrupted", Revision: plan.revision(), Actions: []string{"recreate"}, Reason: "Recréation interrompue : relancez Recréer pour terminer"})
	}
	// A small worker pool bounds statistics reads and observation latency.
	var wg sync.WaitGroup
	jobs := make(chan int)
	for range 4 {
		wg.Go(func() {
			for i := range jobs {
				if r.Containers[i].Status == "running" {
					if value, err := e.Stats(ctx, r.Containers[i].ID); err == nil {
						r.Containers[i].Resources = &value
					}
				}
			}
		})
	}
	for i := range r.Containers {
		jobs <- i
	}
	close(jobs)
	wg.Wait()
	sort.Slice(r.Containers, func(i, j int) bool { return r.Containers[i].Name < r.Containers[j].Name })
	sort.Slice(r.Projects, func(i, j int) bool { return r.Projects[i].Name < r.Projects[j].Name })
	return r
}

func (m *Manager) externalImageEngine(ctx context.Context) (Engine, error) {
	e, err := m.serviceEngine(ctx)
	if client, ok := e.(*docker.Client); ok {
		client.UseDockerLogin()
	}
	return e, err
}

func (m *Manager) ExternalWork(action string, request ExternalRequest) tasks.Work {
	return func(ctx context.Context, p *tasks.Progress) error {
		if m.Reason != "" {
			return errors.New(m.Reason)
		}
		if err := ValidateExternalRequest(action, request); err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(ctx, 15*time.Minute)
		defer cancel()
		e, err := m.externalImageEngine(ctx)
		if err != nil {
			return err
		}
		defer e.Close()
		if pending, err := m.loadExternalPlan(); err == nil {
			if action != "recreate" || request.Target != pending.Original.ID || request.Revision != pending.revision() {
				return errors.New("terminez la recréation interrompue avant une autre opération")
			}
			return m.resumeExternal(ctx, e, p, pending)
		} else if !errors.Is(err, os.ErrNotExist) {
			return errors.New("plan de recréation invalide")
		}
		all, err := e.Containers(ctx)
		if err != nil {
			return err
		}
		selected := []docker.Container{}
		for _, c := range all {
			match := c.ID == request.Target || (strings.HasPrefix(request.Target, "project-") && c.Config.Labels[composeProjectLabel] != "" && projectID(c.Config.Labels[composeProjectLabel]) == request.Target)
			if !match {
				continue
			}
			if externalProtected(c) || externalControlled(c) || c.State.Paused {
				return errors.New("ce conteneur utilise sa gestion dédiée ; aucune modification effectuée")
			}
			selected = append(selected, c)
		}
		if len(selected) == 0 || externalRevision(selected) != request.Revision {
			return errors.New("déploiement modifié ou absent ; actualisez Services avant de réessayer")
		}
		if err = p.Step("Contrôle du déploiement Docker sélectionné"); err != nil {
			return err
		}
		if action == "recreate" || action == "update" {
			if selected[0].Config.Labels[composeProjectLabel] == "" && selected[0].Config.Labels[composeServiceLabel] != "" {
				return errors.New("métadonnées Compose incomplètes ; recréation indépendante refusée")
			}
			if selected[0].Config.Labels[composeProjectLabel] != "" {
				// A per-container operation must not silently replace its replicas.
				if !strings.HasPrefix(request.Target, "project-") {
					for _, c := range all {
						if c.ID != selected[0].ID && c.Config.Labels[composeProjectLabel] == selected[0].Config.Labels[composeProjectLabel] && c.Config.Labels[composeServiceLabel] == selected[0].Config.Labels[composeServiceLabel] {
							return errors.New("utilisez les actions du projet pour recréer ce service répliqué")
						}
					}
				}
				return m.composeRecreate(ctx, e, selected, action, p)
			}
			if len(selected) != 1 {
				return errors.New("projet Compose incomplet")
			}
			return m.recreateExternal(ctx, e, selected[0], action, p)
		}
		for _, summary := range selected {
			// Inspect by immutable ID immediately before mutation, never by name.
			c, err := e.Container(ctx, summary.ID)
			if err != nil {
				return err
			}
			if externalProtected(c) || externalControlled(c) || externalRevision([]docker.Container{c}) != externalRevision([]docker.Container{summary}) {
				return errors.New("identité du conteneur modifiée")
			}
			switch action {
			case "start":
				err = e.Start(ctx, c.ID)
			case "stop":
				err = e.Stop(ctx, c.ID)
			case "restart":
				err = e.Restart(ctx, c.ID)
			case "remove":
				if c.State.Running || c.State.Restarting {
					err = e.Stop(ctx, c.ID)
				}
				if err == nil {
					err = e.RemoveContainer(ctx, c.ID)
					if errors.Is(err, docker.ErrNotFound) {
						err = nil
					}
				}
			}
			if err != nil {
				return err
			}
		}
		return p.Step("Opération Docker terminée ; volumes conservés")
	}
}

// La disponibilité du plugin Compose est une propriété de l’hôte : le relevé
// périodique la mémorise quelques minutes au lieu de lancer un processus à
// chaque observation. L’installation de Docker et un échec Compose l’invalident.
const composeProbeTTL = 5 * time.Minute

var composeProbe struct {
	sync.Mutex
	checked time.Time
	err     error
}

var composeVersionCommand = func(ctx context.Context) error {
	_, err := composeCommand(ctx, "/", "--host", "unix:///var/run/docker.sock", "compose", "version", "--short")
	return err
}

func composeAvailable(ctx context.Context) error {
	composeProbe.Lock()
	defer composeProbe.Unlock()
	now := time.Now()
	if !composeProbe.checked.IsZero() && now.Sub(composeProbe.checked) >= 0 && now.Sub(composeProbe.checked) < composeProbeTTL {
		return composeProbe.err
	}
	probeCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	err := composeVersionCommand(probeCtx)
	if ctx.Err() != nil {
		// Une observation annulée ne prouve rien sur le plugin.
		return err
	}
	composeProbe.checked, composeProbe.err = now, err
	return err
}

func invalidateComposeProbe() {
	composeProbe.Lock()
	composeProbe.checked, composeProbe.err = time.Time{}, nil
	composeProbe.Unlock()
}

// Le verdict de recréation dépend de la configuration complète, immuable pour
// une même révision (ID, nom, image, labels). Le relevé périodique le réutilise
// au lieu d’inspecter chaque conteneur ; recreateExternal revérifie toujours.
const externalRecreateCacheLimit = 512

type externalRecreateKey struct {
	manager      *Manager
	id, revision string
}

var externalRecreateCache struct {
	sync.Mutex
	verdicts map[externalRecreateKey]bool
}

func (m *Manager) externalRecreatable(ctx context.Context, engine snapshotEngine, id, revision string) bool {
	key := externalRecreateKey{m, id, revision}
	externalRecreateCache.Lock()
	verdict, ok := externalRecreateCache.verdicts[key]
	externalRecreateCache.Unlock()
	if ok {
		return verdict
	}
	snapshot, err := engine.Snapshot(ctx, id)
	if err != nil {
		// Erreur Docker transitoire : ne pas mémoriser.
		return false
	}
	_, err = snapshot.RecreateSpec()
	verdict = err == nil
	externalRecreateCache.Lock()
	if externalRecreateCache.verdicts == nil || len(externalRecreateCache.verdicts) >= externalRecreateCacheLimit {
		externalRecreateCache.verdicts = map[externalRecreateKey]bool{}
	}
	externalRecreateCache.verdicts[key] = verdict
	externalRecreateCache.Unlock()
	return verdict
}

func composeCommand(ctx context.Context, directory string, args ...string) ([]byte, error) {
	command := exec.CommandContext(ctx, "docker", args...)
	command.Dir = directory
	// Do not inherit a remote Docker context or Compose options from Jeehost's
	// own environment. All deployment selection is passed as separate arguments.
	for _, value := range os.Environ() {
		key, _, _ := strings.Cut(value, "=")
		if !strings.HasPrefix(key, "DOCKER_") && !strings.HasPrefix(key, "COMPOSE_") {
			command.Env = append(command.Env, value)
		}
	}
	var output, diagnostic logs.Buffer
	command.Stdout, command.Stderr = &output, &diagnostic
	err := command.Run()
	if err != nil {
		return nil, errors.New("commande Compose échouée ; vérifiez les fichiers d’origine, les images et le moteur Docker")
	}
	return []byte(output.Snapshot().Logs), nil
}

func (m *Manager) composeRecreate(ctx context.Context, e Engine, items []docker.Container, action string, p *tasks.Progress) error {
	source, err := composeFor(items)
	if err != nil {
		return err
	}
	base := []string{"--host", "unix:///var/run/docker.sock", "compose", "--ansi", "never", "--project-name", source.Project, "--project-directory", source.Directory}
	for _, file := range source.Files {
		if file == m.composeImageOverridePath(source.Project) {
			continue
		}
		base = append(base, "--file", file)
	}
	for _, file := range source.EnvFiles {
		base = append(base, "--env-file", file)
	}
	run := m.ComposeRun
	if run == nil {
		run = func(ctx context.Context, directory string, args ...string) ([]byte, error) {
			output, err := composeCommand(ctx, directory, args...)
			if err != nil {
				// Un échec réel peut venir d’un plugin retiré : revérifier au prochain relevé.
				invalidateComposeProbe()
			}
			return output, err
		}
	}
	output, err := run(ctx, source.Directory, append(slices.Clone(base), "config", "--format", "json")...)
	if err != nil {
		return err
	}
	var config struct {
		Services map[string]struct {
			Image         string            `json:"image"`
			ContainerName string            `json:"container_name"`
			Labels        map[string]string `json:"labels"`
		}
	}
	if json.Unmarshal(output, &config) != nil {
		return errors.New("configuration Compose invalide ou trop volumineuse")
	}
	counts := map[string]int{}
	for _, c := range items {
		name := c.Config.Labels[composeServiceLabel]
		definition, ok := config.Services[name]
		if !ok || name == "" || strings.HasPrefix(name, "-") || definition.ContainerName == ContainerName || definition.Labels["io.jeehost.managed"] != "" {
			return errors.New("service Compose absent ou réservé à Jeehost")
		}
		counts[name]++
	}
	names := make([]string, 0, len(counts))
	for name := range counts {
		names = append(names, name)
	}
	sort.Strings(names)
	if m.automaticImages != nil {
		// Keep the override durable: Compose records its path in container
		// metadata, which must remain usable after a restart or a failed pull.
		type pinnedService struct {
			Image  string            `json:"image"`
			Labels map[string]string `json:"labels"`
		}
		override := map[string]pinnedService{}
		for _, c := range items {
			name := c.Config.Labels[composeServiceLabel]
			reference, err := normalizedImageReference(config.Services[name].Image)
			if err != nil {
				return err
			}
			tracked := c.Config.Labels["io.jeehost.image-reference"]
			if tracked == "" {
				tracked = c.Config.Image
			}
			current, err := normalizedImageReference(tracked)
			if err != nil || current != reference {
				return errors.New("image du Compose modifiée depuis la vérification")
			}
			manifest, err := m.resolveUpdateImage(ctx, e, reference)
			if err != nil {
				return err
			}
			override[name] = pinnedService{Image: Repository(reference) + "@" + manifest.Digest, Labels: map[string]string{"io.jeehost.image-reference": reference}}
		}
		path := m.composeImageOverridePath(source.Project)
		if err = atomicfile.WriteJSON(path, map[string]any{"services": override}); err != nil {
			return err
		}
		base = append(base, "--file", path)
	}
	if action == "update" {
		if err = p.Step("Téléchargement des images du projet Compose"); err != nil {
			return err
		}
		if _, err = run(ctx, source.Directory, append(append(slices.Clone(base), "pull"), names...)...); err != nil {
			return err
		}
	}
	if err = p.Step("Recréation depuis le Compose d’origine ; volumes conservés"); err != nil {
		return err
	}
	args := append(slices.Clone(base), "up", "--detach", "--no-start", "--no-deps", "--force-recreate", "--no-build", "--pull", "never")
	for _, name := range names {
		args = append(args, "--scale", fmt.Sprintf("%s=%d", name, counts[name]))
	}
	args = append(args, names...)
	_, err = run(ctx, source.Directory, args...)
	if err != nil {
		return err
	}
	// --no-start prevents a stopped service from running even briefly. Start
	// only the corresponding replicas that were running before replacement.
	current, err := e.Containers(ctx)
	if err != nil {
		return err
	}
	for _, before := range items {
		if !before.State.Running {
			continue
		}
		matched := false
		for _, after := range current {
			if after.Config.Labels[composeProjectLabel] == source.Project && after.Config.Labels[composeServiceLabel] == before.Config.Labels[composeServiceLabel] && after.Config.Labels["com.docker.compose.container-number"] == before.Config.Labels["com.docker.compose.container-number"] {
				if externalProtected(after) || externalControlled(after) {
					return errors.New("remplacement Compose géré ailleurs")
				}
				if err = e.Start(ctx, after.ID); err != nil {
					return err
				}
				matched = true
			}
		}
		if !matched {
			return errors.New("réplica Compose recréé introuvable ; vérifiez le projet")
		}
	}
	return nil
}

// ExternalLogs is an explicit read of a discovered container, with the same
// bounded reader as the other Docker logs. Configuration and secrets are absent.
func (m *Manager) ExternalLogs(ctx context.Context, id string, before ...string) (logs.Snapshot, error) {
	if !containerIDPattern.MatchString(id) {
		return logs.Snapshot{}, errors.New("identifiant invalide")
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	l, err := lock.AcquireRead(m.Tasks.LockPath)
	if err != nil {
		return logs.Snapshot{}, err
	}
	defer l.Close()
	e, err := m.serviceEngine(ctx)
	if err != nil {
		return logs.Snapshot{}, err
	}
	defer e.Close()
	c, err := e.Container(ctx, id)
	if err != nil {
		return logs.Snapshot{}, err
	}
	if externalProtected(c) {
		return logs.Snapshot{}, errors.New("utilisez les journaux du service dédié")
	}
	return readDockerLogs(ctx, e, c, before)
}

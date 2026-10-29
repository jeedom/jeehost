package deploy

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/jeedom/jeego/internal/docker"
	"github.com/jeedom/jeego/internal/tasks"
)

var externalName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,255}$`)

func (m *Manager) composeImageOverridePath(project string) string {
	return filepath.Join(filepath.Dir(m.StatePath), "compose-image-overrides", projectID(project)+".json")
}

func (m *Manager) managedImageIdentity(key string) string {
	target, _ := m.managedImageState(key)
	return target.Identity
}

// Read only the persisted selection, without Docker or registry access. Status
// polling can reconcile a completed manual replacement with its previous check.
func (m *Manager) managedImageState(key string) (imageUpdateTarget, bool) {
	if key == "jeedom" {
		s, err := LoadState(m.StatePath)
		if err == nil {
			t := imageUpdateTarget{Identity: s.ID + ":" + s.ContainerID, Members: []imageUpdateMember{{s.Settings.Image, s.PinnedImage, s.ImageID}}}
			return t, s.Phase == "ready" && s.ImageChange == nil && s.HostChange == nil && s.Reset == nil
		}
	} else if key == "service:mosquitto" {
		s, err := m.loadMosquitto()
		if err == nil && !s.isRemoved() {
			t := imageUpdateTarget{Identity: s.ID + ":" + s.ContainerID, Members: []imageUpdateMember{{s.Reference, s.PinnedImage, s.ImageID}}}
			return t, s.Replacement == nil
		}
	} else if id, ok := strings.CutPrefix(key, "service:"); ok {
		s, err := m.loadServiceState(id)
		if err == nil && !s.Removed {
			t := imageUpdateTarget{Identity: s.ID}
			for _, member := range s.Current.Members {
				t.Identity += ":" + member.ContainerID
				t.Members = append(t.Members, imageUpdateMember{member.Reference, member.PinnedImage, member.ImageID})
			}
			return t, s.Pending == nil
		}
	}
	return imageUpdateTarget{}, false
}

// Docker accepts familiar names; registry reads require an explicit host/tag.
func normalizedImageReference(reference string) (string, error) {
	if strings.HasPrefix(reference, "sha256:") || strings.ContainsAny(reference, "\r\n\x00") {
		return "", errors.New("image locale sans référence de registre")
	}
	first, _, slash := strings.Cut(reference, "/")
	if !slash || (!strings.ContainsAny(first, ".:") && first != "localhost") {
		if !slash {
			reference = "library/" + reference
		}
		reference = "docker.io/" + reference
	}
	if !strings.Contains(reference, "@") && !strings.Contains(reference[strings.LastIndex(reference, "/")+1:], ":") {
		reference += ":latest"
	}
	if !referencePattern.MatchString(reference) || strings.Contains(reference, "..") || len(reference) > 512 {
		return "", errors.New("référence d’image non vérifiable")
	}
	return reference, nil
}

// No observation methods here: the caller already holds the operation lock.
// Definitions/configurations remain local and never enter the public check cache.
func (m *Manager) imageUpdateTargets(ctx context.Context) (map[string]imageUpdateTarget, error) {
	e, err := m.serviceEngine(ctx)
	if err != nil {
		return nil, err
	}
	defer e.Close()
	result := map[string]imageUpdateTarget{}
	state, stateErr := LoadState(m.StatePath)
	if stateErr == nil && state.Phase == "ready" {
		t := imageUpdateTarget{Name: "Jeedom", Identity: state.ID + ":" + state.ContainerID, Running: state.Desired == "running" && state.Mode != "maintenance" && !state.PendingStop}
		c, err := e.Container(ctx, ContainerName)
		if err == nil {
			err = m.validateContainer(c, state)
		}
		if err != nil {
			t.Error = "Conteneur Jeedom absent ou identité modifiée"
		}
		t.Running = t.Running && c.State.Running && !c.State.Paused && !c.State.Restarting && state.ImageChange == nil && state.HostChange == nil && state.Reset == nil
		t.Members = []imageUpdateMember{{state.Settings.Image, state.PinnedImage, state.ImageID}}
		if state.ImageChange != nil || state.HostChange != nil || state.Reset != nil {
			t.Error = "Maintenance Jeedom en attente"
		}
		result["jeedom"] = t
	} else if stateErr != nil && !errors.Is(stateErr, os.ErrNotExist) {
		return nil, stateErr
	}
	for _, service := range m.Services() {
		if service.Error != "" {
			return nil, errors.New(service.Error)
		}
		if service.Definition == nil {
			continue
		}
		t := imageUpdateTarget{Name: service.Name, Running: true}
		if service.Definition.Integration == "mqtt2" {
			s, err := m.loadMosquitto()
			if errors.Is(err, os.ErrNotExist) || err == nil && s.isRemoved() {
				continue
			}
			if err != nil {
				return nil, err
			}
			t.Identity = s.ID + ":" + s.ContainerID
			t.Members = []imageUpdateMember{{s.Reference, s.PinnedImage, s.ImageID}}
			c, err := e.Container(ctx, MosquittoName)
			if err == nil {
				err = validateMosquitto(c, s)
			}
			if err != nil {
				t.Error = "Conteneur Mosquitto absent ou identité modifiée"
			}
			t.Running = c.State.Running && !c.State.Paused && !c.State.Restarting && s.Replacement == nil
			if s.Replacement != nil {
				t.Error = "Remplacement Mosquitto en attente"
			}
		} else {
			s, err := m.loadServiceState(service.ID)
			if errors.Is(err, os.ErrNotExist) || err == nil && s.Removed {
				continue
			}
			if err != nil {
				return nil, err
			}
			t.Identity = s.ID
			for i, member := range s.Current.Members {
				t.Identity += ":" + member.ContainerID
				t.Members = append(t.Members, imageUpdateMember{member.Reference, member.PinnedImage, member.ImageID})
				c, err := e.Container(ctx, serviceName(s.Current.Definition, s.Current.Definition.Containers[i]))
				if err == nil {
					err = validateServiceContainer(c, s, s.Current, i)
				}
				if err != nil {
					t.Error = "Conteneur de service absent ou identité modifiée"
				}
				t.Running = t.Running && c.State.Running && !c.State.Paused && !c.State.Restarting && s.Pending == nil
			}
			if s.Pending != nil {
				t.Error = "Opération de service en attente"
			}
		}
		result["service:"+service.ID] = t
	}
	all, err := e.Containers(ctx)
	if err != nil {
		return nil, err
	}
	_, pending := m.loadExternalPlan()
	if pending != nil && !errors.Is(pending, os.ErrNotExist) {
		return nil, pending
	}
	groups := map[string][]docker.Container{}
	for _, c := range all {
		if externalProtected(c) {
			continue
		}
		key := "docker:" + strings.TrimPrefix(c.Name, "/")
		if project := c.Config.Labels[composeProjectLabel]; project != "" {
			key = "compose:" + project
		}
		if validImageUpdateKey(key) {
			groups[key] = append(groups[key], c)
		}
	}
	for key, members := range groups {
		slices.SortFunc(members, func(a, b docker.Container) int { return strings.Compare(a.Name, b.Name) })
		t := imageUpdateTarget{Name: strings.SplitN(key, ":", 2)[1], Identity: externalRevision(members), Running: true}
		for _, c := range members {
			if externalControlled(c) || c.State.Paused || !containerIDPattern.MatchString(c.ID) {
				t.Error = "Conteneur géré par un autre orchestrateur ou en pause"
			}
			if pending == nil {
				t.Error = "Recréation Docker en attente"
			}
			t.Running = t.Running && c.State.Running && !c.State.Restarting
			reference := c.Config.Labels["io.jeego.image-reference"]
			if reference == "" {
				reference = c.Config.Image
			}
			reference, err := normalizedImageReference(reference)
			if err != nil {
				t.Error = err.Error()
			}
			// RepoDigests associates the running local ID with its registry
			// manifest, including classic and containerd stores.
			pinned := ""
			image, inspectErr := e.InspectImage(ctx, c.Image)
			if inspectErr != nil || image.ID != c.Image {
				t.Error = "Image active Docker inaccessible"
			} else if image.Os != "linux" || image.Architecture != m.Arch {
				t.Error = "Mise à jour automatique indisponible pour une image d’une autre architecture"
			}
			for _, digest := range image.RepoDigests {
				if ref, err := normalizedImageReference(digest); err == nil && Repository(ref) == Repository(reference) {
					pinned = ref
					break
				}
			}
			t.Members = append(t.Members, imageUpdateMember{reference, pinned, c.Image})
		}
		if strings.HasPrefix(key, "compose:") {
			if _, err := composeFor(members); err != nil {
				t.Error = err.Error()
			}
		} else if members[0].Config.Labels[composeServiceLabel] != "" {
			t.Error = "Métadonnées Compose incomplètes"
		}
		result[key] = t
	}
	if len(result) > 256 {
		return nil, errors.New("trop de services pour une vérification d’images")
	}
	return result, nil
}

func (m *Manager) imageUpdateWork(ctx context.Context, key string, target imageUpdateTarget) (tasks.Work, error) {
	if key == "jeedom" {
		return m.replaceImageWork(replacementOptions{strategy: ImageDirect}), nil
	}
	if id, ok := strings.CutPrefix(key, "service:"); ok {
		for _, service := range m.Services() {
			if service.ID == id {
				return PrepareServiceWork(service, "update", ServiceRequest{})
			}
		}
		return nil, errors.New("service retiré")
	}
	e, err := m.serviceEngine(ctx)
	if err != nil {
		return nil, err
	}
	defer e.Close()
	request := ExternalRequest{Revision: target.Identity, Confirm: true}
	if project, ok := strings.CutPrefix(key, "compose:"); ok {
		request.Target = projectID(project)
	} else {
		c, err := e.Container(ctx, strings.TrimPrefix(key, "docker:"))
		if err != nil {
			return nil, err
		}
		request.Target = c.ID
	}
	return m.ExternalWork("update", request), nil
}

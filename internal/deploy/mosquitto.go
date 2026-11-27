package deploy

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/jeedom/jeego/internal/atomicfile"
	"github.com/jeedom/jeego/internal/docker"
	"github.com/jeedom/jeego/internal/lock"
	"github.com/jeedom/jeego/internal/tasks"
)

const MosquittoName = "jeego-mosquitto"
const MosquittoVolume = "jeego-mosquitto-data"

const legacyMosquittoImage = "docker.io/library/eclipse-mosquitto:2.0"

func legacyMosquittoDefinition() ServiceManifest {
	return ServiceManifest{
		SchemaVersion: 1, ID: "mosquitto", Name: "Mosquitto", Integration: "mqtt2",
		SetupHint: "Mettez à jour MQTT Manager et ouvrez sa configuration pour déclarer le broker.",
		Containers: []ServiceContainer{{
			ID: "broker", Image: legacyMosquittoImage, Network: "bridge",
			LocalPorts: []ServicePort{{Container: 1883, Host: "1883"}, {Container: 8883, Host: "8883"}},
		}},
	}
}

const mqttData = "plugins/mqtt2/data"
const mqttCertificates = "plugins/mqtt2/core/config"
const mqttConfigHeader = "# MQTT2 broker managed by Jeego\n"

// The service owns its repository, mounts, command and container name.
// Clients may select a tag or registry digest within that repository.
type MosquittoChange struct {
	Network     *MosquittoNetwork `json:"network,omitempty"`
	Reference   string            `json:"reference,omitempty"`
	PinnedImage string            `json:"pinned_image"`
	ImageID     string            `json:"image_id"`
}

type MosquittoState struct {
	DefaultImage  string            `json:"default_image,omitempty"`
	Network       *MosquittoNetwork `json:"network,omitempty"`
	Removed       *bool             `json:"removed,omitempty"`
	ImageHistory  []PreviousImage   `json:"image_history,omitempty"`
	Reference     string            `json:"reference,omitempty"`
	DataReady     bool              `json:"data_ready"`
	Replacement   *MosquittoChange  `json:"replacement,omitempty"`
	SchemaVersion int               `json:"schema_version"`
	ID            string            `json:"id"`
	JeedomID      string            `json:"jeedom_id"`
	PinnedImage   string            `json:"pinned_image"`
	ImageID       string            `json:"image_id"`
	ContainerID   string            `json:"container_id,omitempty"`
	ConfigRoot    string            `json:"config_root"`
}

func (s MosquittoState) isRemoved() bool {
	if s.Removed != nil {
		return *s.Removed
	}
	// Older states did not distinguish removal from an interrupted creation.
	// Keep their existing UI interpretation; new operations persist the intent.
	return s.ContainerID == "" && s.Replacement == nil
}

type ServiceStatus struct {
	Ports           map[string][]ServicePort `json:"ports,omitempty"`
	ObservationBusy bool                     `json:"observation_busy,omitempty"`
	Parameters      map[string]string        `json:"parameters,omitempty"`
	Containers      []ServiceContainerStatus `json:"containers,omitempty"`
	Pending         bool                     `json:"pending,omitempty"`
	Removed         bool                     `json:"removed,omitempty"`
	ImageHistory    []PreviousImage          `json:"image_history,omitempty"`
	ID              string                   `json:"id"`
	Name            string                   `json:"name"`
	Status          string                   `json:"status"`
	Image           string                   `json:"image"`
	PinnedImage     string                   `json:"pinned_image,omitempty"`
	PendingImage    string                   `json:"pending_image,omitempty"`
	Installed       bool                     `json:"installed"`
	ConfigReady     bool                     `json:"config_ready"`
	Error           string                   `json:"error,omitempty"`
	Resources       *docker.Resources        `json:"resources,omitempty"`
	ResourcesError  string                   `json:"resources_error,omitempty"`
	Disk            *DiskResources           `json:"disk,omitempty"`
}

func (m *Manager) mosquittoPath() string {
	return filepath.Join(filepath.Dir(m.StatePath), "mosquitto.json")
}
func (m *Manager) loadMosquitto() (MosquittoState, error) {
	var s MosquittoState
	if err := atomicfile.ReadJSON(m.mosquittoPath(), &s); err != nil {
		return s, err
	}
	if s.Reference == "" {
		s.Reference = legacyMosquittoImage
	}
	if s.DefaultImage != "" {
		if ref, err := ImageReference(legacyMosquittoImage, s.DefaultImage); err != nil || ref != s.DefaultImage {
			return s, errors.New("image par défaut Mosquitto invalide")
		}
	}
	if ref, err := ImageReference(legacyMosquittoImage, s.Reference); err != nil || ref != s.Reference {
		return s, errors.New("référence Mosquitto invalide")
	}
	if err := validateImageHistory(legacyMosquittoImage, s.ImageHistory); err != nil {
		return s, err
	}
	if err := validateMosquittoNetwork(legacyMosquittoDefinition(), s.Network); err != nil {
		return s, err
	}
	if change := s.Replacement; change != nil {
		if err := validateMosquittoNetwork(legacyMosquittoDefinition(), change.Network); err != nil {
			return s, err
		}
		if change.Reference == "" {
			change.Reference = s.Reference
		}
		if ref, err := ImageReference(legacyMosquittoImage, change.Reference); err != nil || ref != change.Reference {
			return s, errors.New("référence du remplacement Mosquitto invalide")
		}
		ref, digest, ok := strings.Cut(change.PinnedImage, "@")
		if !ok || ref != Repository(legacyMosquittoImage) || !digestPattern.MatchString(digest) || !digestPattern.MatchString(change.ImageID) {
			return s, errors.New("remplacement Mosquitto invalide")
		}
	}
	id, err := hex.DecodeString(s.ID)
	jeedomID, jeedomErr := hex.DecodeString(s.JeedomID)
	ref, digest, ok := strings.Cut(s.PinnedImage, "@")
	if err != nil || jeedomErr != nil || len(id) != 16 || len(jeedomID) != 16 || s.SchemaVersion != 1 || !ok || ref != Repository(legacyMosquittoImage) || !digestPattern.MatchString(digest) || !digestPattern.MatchString(s.ImageID) || (s.ContainerID != "" && !containerIDPattern.MatchString(s.ContainerID)) || !filepath.IsAbs(s.ConfigRoot) || filepath.Clean(s.ConfigRoot) == "/" {
		return s, errors.New("état Mosquitto invalide ; aucune ressource modifiée")
	}
	return s, nil
}

func (m *Manager) serviceEngine(ctx context.Context) (Engine, error) {
	e, err := m.Engine()
	if err != nil {
		return nil, err
	}
	// Core registry credentials must never be sent to Docker Hub.
	if client, ok := e.(*docker.Client); ok {
		client.Auth = ""
	}
	if _, err = e.Negotiate(ctx); err != nil {
		e.Close()
		return nil, err
	}
	return e, nil
}

func jeedomHTMLRoot(ctx context.Context, e Engine, s State) (string, error) {
	if s.Phase != "ready" || s.Reset != nil || s.ImageChange != nil || s.HostChange != nil {
		return "", errors.New("terminez d’abord l’installation ou la maintenance Jeedom")
	}
	v, err := e.Volume(ctx, HTMLVolume)
	if err != nil {
		return "", err
	}
	if err = validateResetVolume(v, s.ID, HTMLVolume); err != nil {
		return "", err
	}
	if !filepath.IsAbs(v.Mountpoint) || filepath.Clean(v.Mountpoint) == "/" {
		return "", errors.New("stockage Jeedom inaccessible")
	}
	return filepath.Clean(v.Mountpoint), nil
}

func (m *Manager) mosquittoRoot(ctx context.Context, e Engine, s State) (string, error) {
	root, err := jeedomHTMLRoot(ctx, e, s)
	if err != nil {
		return "", err
	}
	for _, part := range []string{mqttData, mqttCertificates} {
		path := filepath.Join(root, part)
		actual, err := filepath.EvalSymlinks(path)
		if err != nil || actual != path {
			return "", errors.New("dossiers MQTT2 absents ou liens symboliques ; préparez la configuration dans MQTT2 en mode Jeego")
		}
		info, err := os.Stat(path)
		if err != nil || !info.IsDir() {
			return "", errors.New("dossier MQTT2 invalide")
		}
	}
	return root, nil
}

func checkMQTTConfig(root string, requireHeader bool) error {
	r, err := os.OpenRoot(filepath.Join(root, mqttData))
	if err != nil {
		return errors.New("configuration MQTT2 inaccessible")
	}
	defer r.Close()
	f, _, err := openRegular(r, "mosquitto.conf")
	if err != nil {
		return errors.New("fichier mosquitto.conf absent ou inaccessible dans MQTT Manager")
	}
	defer f.Close()
	if !requireHeader {
		return nil
	}
	header := make([]byte, len(mqttConfigHeader))
	if _, err = io.ReadFull(f, header); err != nil || string(header) != mqttConfigHeader {
		return errors.New("préparez la configuration de Mosquitto depuis MQTT Manager")
	}
	return nil
}

func mosquittoSpec(definition ServiceManifest, s MosquittoState) docker.Create {
	d := mosquittoDefinition(definition, s.Network)
	return serviceSpec(d, d.Containers[0], s.ID, s.PinnedImage, s.ConfigRoot, nil)
}

// validateMosquitto reconnaît le broker par son identité seulement. Les
// anciens montages MQTT2 sous /var/www/html et l’ancienne commande restent
// acceptés : seule la cible du volume de données est contrôlée, inchangée.
func validateMosquitto(c docker.Container, s MosquittoState) error {
	return validateOwnedContainer(c, "conteneur", MosquittoName, s.ID, "mosquitto", s.PinnedImage, s.ImageID, s.ContainerID, []docker.VolumeMount{{Type: "volume", Source: MosquittoVolume, Target: "/mosquitto/data"}})
}

func (m *Manager) MosquittoStatus(ctx context.Context) ServiceStatus {
	return m.mosquittoStatus(ctx, nil)
}

// mosquittoStatus utilise le moteur partagé s’il est fourni, sans le fermer.
func (m *Manager) mosquittoStatus(ctx context.Context, shared Engine) (r ServiceStatus) {
	definition, definitionErr := m.loadServiceDefinition("mosquitto")
	if definitionErr != nil {
		definition = legacyMosquittoDefinition()
	}
	r = ServiceStatus{Name: definition.Name, Status: "not-installed", Image: definition.Containers[0].Image}
	l, err := lock.AcquireRead(m.Tasks.LockPath)
	if err != nil {
		if errors.Is(err, lock.ErrBusy) {
			r.Status, r.ObservationBusy = "busy", true
		} else {
			r.Status, r.Error = "unavailable", err.Error()
		}
		return r
	}
	defer l.Close()
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	e := shared
	if e == nil {
		e, err = m.serviceEngine(ctx)
		if err != nil {
			r.Status, r.Error = "unavailable", err.Error()
			return r
		}
		defer e.Close()
	}
	s, err := m.loadMosquitto()
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		r.Status, r.Error = "conflict", err.Error()
		return r
	}
	needsSetup := errors.Is(err, os.ErrNotExist) || s.isRemoved()
	if deployment, err := LoadState(m.StatePath); err == nil {
		if root, err := m.mosquittoRoot(ctx, e, deployment); err == nil {
			r.ConfigReady = checkMQTTConfig(root, needsSetup) == nil
		}
	}
	c, containerErr := e.Container(ctx, MosquittoName)
	if errors.Is(err, os.ErrNotExist) {
		if containerErr == nil {
			r.Status, r.Error = "conflict", conflict("conteneur", MosquittoName).Error()
		} else if !errors.Is(containerErr, docker.ErrNotFound) {
			r.Status, r.Error = "unavailable", containerErr.Error()
		}
		return r
	}
	r.Installed, r.PinnedImage, r.Image = true, s.PinnedImage, s.Reference
	if s.Network != nil {
		r.Ports = editableServicePorts(definition, nil, map[string][]ServicePort{"broker": s.Network.Ports})
	}
	defer func() {
		d := mosquittoDefinition(definition, s.Network)
		containerID := ""
		if containerErr == nil {
			containerID = c.ID
		}
		r.Containers = []ServiceContainerStatus{{ContainerID: containerID, ID: "broker", Name: MosquittoName, Status: r.Status, Image: r.Image, PinnedImage: r.PinnedImage, ImageHistory: r.ImageHistory, Resources: r.Resources, Network: d.Containers[0].Network, Ports: resolvedServicePorts(d.Containers[0], nil)}}
	}()
	r.ImageHistory = s.ImageHistory
	if s.Replacement != nil {
		r.Pending = true
		r.PendingImage = s.Replacement.Reference
	}
	r.Disk = m.volumeResources(s.ID, map[string]string{MosquittoVolume: "mosquitto-data"})
	if errors.Is(containerErr, docker.ErrNotFound) {
		r.Status = "missing"
		r.Removed = s.isRemoved()
		r.Installed = !r.Removed
		return r
	}
	if containerErr != nil {
		r.Disk = nil
		r.Status, r.Error = "unavailable", containerErr.Error()
		return r
	}
	if err = validateMosquitto(c, s); err != nil {
		r.Disk = nil
		r.Status, r.Error = "conflict", err.Error()
		return r
	}
	r.Status = containerStatus(c)
	if c.State.Running && !c.State.Paused && !c.State.Restarting {
		resources, err := e.Stats(ctx, c.ID)
		if err != nil {
			r.ResourcesError = "Mesures CPU/RAM temporairement indisponibles"
		} else {
			r.Resources = &resources
		}
	}
	return r
}

func ValidateServiceAction(action string) error {
	if slices.Contains(mosquittoActions, action) {
		return nil
	}
	return errors.New("action de service inconnue")
}

func (m *Manager) MosquittoWork(action string) tasks.Work {
	return m.MosquittoVersionWork(action, "")
}

func (m *Manager) MosquittoVersionWork(action, version string) tasks.Work {
	return m.mosquittoVersionWork(action, version, "")
}

func (m *Manager) MosquittoRevertWork(target string) tasks.Work {
	return func(ctx context.Context, p *tasks.Progress) error {
		if target == "" {
			return errors.New("image précédente requise")
		}
		return m.mosquittoVersionWork("update", "", target)(ctx, p)
	}
}

func (m *Manager) mosquittoVersionWork(action, version, revert string) tasks.Work {
	return m.mosquittoWork(action, version, revert, nil)
}

func (m *Manager) mosquittoWork(action, version, revert string, ports map[string][]ServicePort) tasks.Work {
	return func(ctx context.Context, p *tasks.Progress) error {
		if err := ValidateServiceAction(action); err != nil {
			return err
		}
		if m.Reason != "" {
			return errors.New(m.Reason)
		}
		ctx, cancel := context.WithTimeout(ctx, 35*time.Minute)
		defer cancel()
		e, err := m.serviceEngine(ctx)
		if err != nil {
			return err
		}
		defer e.Close()
		s, err := m.loadMosquitto()
		fresh := errors.Is(err, os.ErrNotExist)
		if err != nil && !fresh {
			return err
		}
		definition, definitionErr := m.loadServiceDefinition("mosquitto")
		if definitionErr != nil {
			if !errors.Is(definitionErr, os.ErrNotExist) {
				return definitionErr
			}
			if fresh {
				return errors.New("déclarez Mosquitto depuis le plugin MQTT Manager")
			}
			definition = legacyMosquittoDefinition()
		}
		if ports != nil && action != "install" && action != "configure" {
			return errors.New("ports réservés à l’installation et à la configuration")
		}
		if s.Replacement != nil && ports != nil {
			return errors.New("remplacement Mosquitto en attente ; reprenez sans nouveaux ports")
		}
		targetNetwork := s.Network
		if fresh || ports != nil {
			bindings := definition.Containers[0].Ports
			if s.Network != nil {
				bindings = s.Network.Ports
			}
			chosen, configured := ports["broker"]
			if configured {
				bindings = chosen
			}
			if _, err := serviceWithPorts(definition, nil, ports); err != nil {
				return err
			}
			if fresh || configured {
				targetNetwork = &MosquittoNetwork{Ports: slices.Clone(bindings)}
			}
		}
		if version != "" && action != "install" && action != "update" {
			return errors.New("le choix de version est réservé à l’installation et à la mise à jour")
		}
		currentReference := s.Reference
		defaultImage := definition.Containers[0].Image
		previousDefault := s.DefaultImage
		if previousDefault == "" {
			previousDefault = legacyMosquittoImage
		}
		applyDefault := action == "install" && defaultImage != previousDefault && s.Replacement == nil
		if fresh || applyDefault {
			currentReference = defaultImage
		}
		reference, err := ImageReference(currentReference, version)
		if err != nil {
			return err
		}
		var previous PreviousImage
		if revert != "" {
			previous, err = findPreviousImage(s.ImageHistory, revert)
			if err != nil {
				return err
			}
			reference = previous.Reference
			if s.Replacement != nil && s.Replacement.PinnedImage != previous.PinnedImage {
				return errors.New("remplacement Mosquitto en attente : reprenez la cible enregistrée")
			}
		}
		if s.Replacement != nil && version != "" && reference != s.Replacement.Reference {
			return errors.New("remplacement Mosquitto en attente : reprenez la cible enregistrée")
		}
		c, lookup := e.Container(ctx, MosquittoName)
		if lookup != nil && !errors.Is(lookup, docker.ErrNotFound) {
			return lookup
		}
		if lookup == nil && (fresh || validateMosquitto(c, s) != nil) {
			return conflict("conteneur", MosquittoName)
		}
		if !fresh && s.isRemoved() && errors.Is(lookup, docker.ErrNotFound) && action != "install" {
			// Un broker retiré n’est recréé que par une installation explicite :
			// aucune image n’est téléchargée et aucun état n’est réécrit ici.
			if action == "stop" || action == "remove" {
				return nil
			}
			return errors.New("Mosquitto retiré ; réinstallez-le")
		}
		if action == "stop" || action == "remove" {
			if fresh {
				return errors.New("conteneur Mosquitto absent")
			}
			if errors.Is(lookup, docker.ErrNotFound) {
				if action == "stop" {
					return errors.New("conteneur Mosquitto absent")
				}
				// Conteneur supprimé hors Jeego : enregistrer le retrait pour que
				// la carte puisse être retirée sans action Docker supplémentaire.
				s.ContainerID = ""
				s.Replacement = nil
				removed := true
				s.Removed = &removed
				return atomicfile.WriteJSON(m.mosquittoPath(), s)
			}
			if err = p.Step("Arrêt de Mosquitto ; Jeedom et les données sont conservés"); err != nil {
				return err
			}
			if err = e.Stop(ctx, c.ID); err != nil {
				return err
			}
			if action == "remove" {
				if err = e.RemoveContainer(ctx, c.ID); err != nil {
					return err
				}
				s.ContainerID = ""
				s.Replacement = nil
				removed := true
				s.Removed = &removed
				return atomicfile.WriteJSON(m.mosquittoPath(), s)
			}
			return nil
		}
		if fresh && action != "install" {
			return errors.New("installez d’abord Mosquitto depuis Services")
		}
		deployment, err := LoadState(m.StatePath)
		if err != nil {
			return err
		}
		root, err := m.mosquittoRoot(ctx, e, deployment)
		if err != nil {
			return err
		}
		reinstall := !fresh && s.isRemoved()
		if err = checkMQTTConfig(root, action == "install" && (fresh || reinstall)); err != nil {
			return err
		}
		if !fresh && lookup == nil && (s.JeedomID != deployment.ID || s.ConfigRoot != root) {
			return errors.New("retirez l’ancien conteneur Mosquitto avant de le rattacher à cette installation Jeedom")
		}
		if definition.Owner == "" && (lookup != nil || s.Replacement != nil || action != "start" && action != "restart") {
			return errors.New("déclarez Mosquitto depuis le plugin MQTT Manager")
		}
		for _, mount := range definition.Containers[0].Mounts {
			if mount.Type == "bind" && mount.enabled(nil) {
				if err = validateServiceBindMount(root, mount.Source); err != nil {
					return err
				}
			}
		}
		if !fresh && lookup == nil {
			// A create response may have been lost after Docker created the exact
			// target. Adopt its validated identity before checking volume consumers.
			if s.ContainerID == "" {
				s.ContainerID = c.ID
				if err = atomicfile.WriteJSON(m.mosquittoPath(), s); err != nil {
					return err
				}
			}
			if err = m.prepareMosquittoVolume(ctx, e, s); err != nil {
				return err
			}
		}
		if fresh {
			id, err := newID()
			if err != nil {
				return err
			}
			s = MosquittoState{SchemaVersion: 1, ID: id, Reference: reference, Network: targetNetwork}
		}
		removed := false
		s.Removed = &removed
		// Pull and persist the target before stopping the existing broker. An
		// interrupted replacement retains its chosen image and existing data.
		if revert != "" && s.Replacement == nil {
			if _, err = m.preparePreviousImage(ctx, e, previous, p); err != nil {
				return err
			}
			s.Replacement = &MosquittoChange{Reference: previous.Reference, PinnedImage: previous.PinnedImage, ImageID: previous.ImageID, Network: s.Network}
			if err = atomicfile.WriteJSON(m.mosquittoPath(), s); err != nil {
				return err
			}
		} else if (fresh || action == "update" || reinstall || applyDefault) && s.Replacement == nil {
			if err = p.Step("Téléchargement de l’image Mosquitto pour linux/" + m.Arch); err != nil {
				return err
			}
			target, image, err := m.pullPinnedImage(ctx, e, p, reference, Repository(legacyMosquittoImage), "digest Mosquitto invalide", "image Mosquitto incompatible")
			if err != nil {
				return err
			}
			if fresh {
				s.PinnedImage, s.ImageID = target, image.ID
			} else {
				s.Replacement = &MosquittoChange{Reference: reference, PinnedImage: target, ImageID: image.ID, Network: s.Network}
				if err = atomicfile.WriteJSON(m.mosquittoPath(), s); err != nil {
					return err
				}
			}
		}
		if !fresh && ports != nil && s.Replacement == nil {
			if _, err := m.preparePreviousImage(ctx, e, PreviousImage{s.Reference, s.PinnedImage, s.ImageID}, p); err != nil {
				return err
			}
			s.Replacement = &MosquittoChange{Reference: s.Reference, PinnedImage: s.PinnedImage, ImageID: s.ImageID, Network: targetNetwork}
			if err = atomicfile.WriteJSON(m.mosquittoPath(), s); err != nil {
				return err
			}
		}
		if s.Replacement != nil {
			if action != "update" && action != "install" && action != "recreate" && action != "configure" {
				return errors.New("remplacement Mosquitto en attente ; reprenez la mise à jour ou la recréation")
			}
			if err = m.prepareMosquittoNetwork(ctx, e, definition, s, s.Replacement.Network, c, lookup == nil); err != nil {
				return err
			}
			if lookup == nil {
				if err = e.Stop(ctx, c.ID); err != nil {
					return err
				}
				if err = e.RemoveContainer(ctx, c.ID); err != nil {
					return err
				}
				lookup = docker.ErrNotFound
			}
			s.ImageHistory = rememberImage(s.ImageHistory, PreviousImage{Reference: s.Reference, PinnedImage: s.PinnedImage, ImageID: s.ImageID}, s.Replacement.PinnedImage)
			s.Reference, s.PinnedImage, s.ImageID, s.ContainerID = s.Replacement.Reference, s.Replacement.PinnedImage, s.Replacement.ImageID, ""
			s.Network = s.Replacement.Network
			s.Replacement = nil
		}

		if fresh || reinstall || applyDefault || action == "install" && s.Reference == defaultImage {
			s.DefaultImage = defaultImage
		}
		s.JeedomID, s.ConfigRoot = deployment.ID, root
		if err = atomicfile.WriteJSON(m.mosquittoPath(), s); err != nil {
			return err
		}
		if definition.Owner != "" {
			if err = m.prepareMosquittoNetwork(ctx, e, definition, s, s.Network, c, lookup == nil); err != nil {
				return err
			}
		}
		if action == "recreate" && lookup == nil {
			if err = e.Stop(ctx, c.ID); err != nil {
				return err
			}
			if err = e.RemoveContainer(ctx, c.ID); err != nil {
				return err
			}
			lookup = docker.ErrNotFound
		}
		if lookup == nil && s.ContainerID == "" {
			s.ContainerID = c.ID
			if err = atomicfile.WriteJSON(m.mosquittoPath(), s); err != nil {
				return err
			}
		}
		if err = m.prepareMosquittoVolume(ctx, e, s); err != nil {
			return err
		}
		s.DataReady = true
		if errors.Is(lookup, docker.ErrNotFound) {
			s.ContainerID = ""
			if err = atomicfile.WriteJSON(m.mosquittoPath(), s); err != nil {
				return err
			}
			if err = p.Step("Création du conteneur Mosquitto avec configuration MQTT2 partagée en lecture seule"); err != nil {
				return err
			}
			id, err := e.CreateContainer(ctx, MosquittoName, mosquittoSpec(definition, s))
			if err != nil {
				return err
			}
			s.ContainerID = id
			if err = atomicfile.WriteJSON(m.mosquittoPath(), s); err != nil {
				return err
			}
			c, err = e.Container(ctx, MosquittoName)
			if err != nil {
				return err
			}
			if err = validateMosquitto(c, s); err != nil {
				return err
			}
		}
		if err = p.Step("Application de la configuration MQTT2 et démarrage de Mosquitto"); err != nil {
			return err
		}
		if c.State.Running {
			err = e.Restart(ctx, c.ID)
		} else {
			err = e.Start(ctx, c.ID)
		}
		if err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(m.PollInterval):
		}
		c, err = e.Container(ctx, MosquittoName)
		if err != nil {
			return err
		}
		if err = validateMosquitto(c, s); err != nil {
			return err
		}
		if !c.State.Running || c.State.Restarting {
			return errors.New("Mosquitto ne reste pas actif ; consultez ses journaux et la configuration MQTT2")
		}
		return p.Step("Mosquitto actif ; configuration partagée, données conservées")
	}
}

func (m *Manager) prepareMosquittoVolume(ctx context.Context, e Engine, s MosquittoState) error {
	v, err := e.Volume(ctx, MosquittoVolume)
	if errors.Is(err, docker.ErrNotFound) {
		if s.DataReady {
			return errors.New("volume des données Mosquitto manquant ; restaurez-le avant de recréer le conteneur")
		}
		if err = e.CreateVolume(ctx, MosquittoVolume, labels(s.ID, "mosquitto-data")); err != nil {
			return err
		}
		v, err = e.Volume(ctx, MosquittoVolume)
	}
	if err != nil {
		return err
	}
	if v.Name != MosquittoVolume || !owned(v.Labels, s.ID, "mosquitto-data") || v.Driver != "local" || len(v.Options) != 0 || !filepath.IsAbs(v.Mountpoint) || filepath.Clean(v.Mountpoint) == "/" {
		return conflict("volume", MosquittoVolume)
	}
	if m.PrepareServiceData != nil {
		return m.PrepareServiceData(v.Mountpoint)
	}
	if err = os.Chown(v.Mountpoint, 33, 33); err != nil {
		return fmt.Errorf("droits du stockage Mosquitto : %w", err)
	}
	return os.Chmod(v.Mountpoint, 0770)
}

func (m *Manager) MosquittoLogs(ctx context.Context) (string, error) {
	l, err := lock.AcquireRead(m.Tasks.LockPath)
	if err != nil {
		return "", err
	}
	defer l.Close()
	s, err := m.loadMosquitto()
	if err != nil {
		return "", err
	}
	e, err := m.serviceEngine(ctx)
	if err != nil {
		return "", err
	}
	defer e.Close()
	c, err := e.Container(ctx, MosquittoName)
	if err != nil {
		return "", err
	}
	if err = validateMosquitto(c, s); err != nil {
		return "", err
	}
	reader, ok := e.(interface {
		Logs(context.Context, string) (string, error)
	})
	if !ok {
		return "", errors.New("journaux Docker indisponibles")
	}
	return reader.Logs(ctx, c.ID)
}

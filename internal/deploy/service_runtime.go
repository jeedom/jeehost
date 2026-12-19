package deploy

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/jeedom/jeehost/internal/atomicfile"
	"github.com/jeedom/jeehost/internal/docker"
	"github.com/jeedom/jeehost/internal/lock"
	"github.com/jeedom/jeehost/internal/logs"
	"github.com/jeedom/jeehost/internal/tasks"
)

type ServiceStatus struct {
	MutationBusy    bool                     `json:"mutation_busy,omitempty"`
	Operation       *ServiceOperation        `json:"operation,omitempty"`
	LastStatus      string                   `json:"last_status,omitempty"`
	ObservedAt      *time.Time               `json:"observed_at,omitempty"`
	Volumes         map[string]string        `json:"volumes,omitempty"`
	JeedomPaths     []string                 `json:"jeedom_paths,omitempty"`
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

type ServiceRequest struct {
	ApplyDefinition bool                     `json:"apply_definition,omitempty"`
	Ports           map[string][]ServicePort `json:"ports,omitempty"`
	Confirm         bool                     `json:"confirm,omitempty"`
	Parameters      map[string]string        `json:"parameters,omitempty"`
	Version         string                   `json:"version,omitempty"`
	Versions        map[string]string        `json:"versions,omitempty"`
	Container       string                   `json:"container,omitempty"`
	Image           string                   `json:"image,omitempty"`
}
type ServiceMember struct {
	Key          string          `json:"key"`
	Reference    string          `json:"reference"`
	PinnedImage  string          `json:"pinned_image"`
	ImageID      string          `json:"image_id"`
	ContainerID  string          `json:"container_id,omitempty"`
	ImageHistory []PreviousImage `json:"image_history,omitempty"`
}
type ServicePlan struct {
	JeedomRoot  string                   `json:"jeedom_root,omitempty"`
	DeviceGroup string                   `json:"device_group,omitempty"`
	Ports       map[string][]ServicePort `json:"ports,omitempty"`
	Definition  ServiceManifest          `json:"definition"`
	Parameters  map[string]string        `json:"parameters"`
	Members     []ServiceMember          `json:"members"`
	PreviousIDs map[string]string        `json:"previous_ids,omitempty"`
}
type ServiceState struct {
	Resources       ServiceResources `json:"resources"`
	SchemaVersion   int              `json:"schema_version"`
	ID              string           `json:"id"`
	Current         ServicePlan      `json:"current"`
	Pending         *ServicePlan     `json:"pending,omitempty"`
	PreparedVolumes map[string]bool  `json:"prepared_volumes,omitempty"`
	Removed         bool             `json:"removed,omitempty"`
}
type ServiceContainerStatus struct {
	StartedAt    time.Time         `json:"-"`
	ContainerID  string            `json:"container_id,omitempty"`
	Network      string            `json:"network,omitempty"`
	Ports        []ServicePort     `json:"ports,omitempty"`
	ID           string            `json:"id"`
	Name         string            `json:"name"`
	Status       string            `json:"status"`
	Image        string            `json:"image"`
	PinnedImage  string            `json:"pinned_image"`
	ImageHistory []PreviousImage   `json:"image_history,omitempty"`
	Resources    *docker.Resources `json:"resources,omitempty"`
}
type serviceNetworkEngine interface {
	Network(context.Context, string) (docker.Network, error)
	CreateNetwork(context.Context, string, map[string]string) error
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

func (m *Manager) serviceStatePath(id string) string {
	return filepath.Join(filepath.Dir(m.StatePath), "services", id+".json")
}
func (p ServicePlan) validate(id string) error {
	if err := p.Definition.Validate(); err != nil {
		return err
	}
	if p.Definition.ID != id || len(p.Members) != len(p.Definition.Containers) {
		return errors.New("plan de service invalide")
	}
	if err := p.validateHostResources(); err != nil {
		return err
	}
	values, err := p.Definition.Values(p.Parameters)
	if err != nil || !reflect.DeepEqual(values, p.Parameters) {
		return errors.New("paramètres du plan de service invalides")
	}
	if _, err := serviceWithPorts(p.Definition, values, p.Ports); err != nil {
		return err
	}
	for i, member := range p.Members {
		c := p.Definition.Containers[i]
		repository, digest, ok := strings.Cut(member.PinnedImage, "@")
		if member.Key != c.ID || !ok || repository != Repository(c.Image) || !digestPattern.MatchString(digest) || !digestPattern.MatchString(member.ImageID) || (member.ContainerID != "" && !containerIDPattern.MatchString(member.ContainerID)) {
			return errors.New("identité de conteneur du service invalide")
		}
		if ref, err := ImageReference(c.Image, member.Reference); err != nil || ref != member.Reference {
			return errors.New("référence de service invalide")
		}
		if err := validateImageHistory(c.Image, member.ImageHistory); err != nil {
			return err
		}
	}
	return nil
}
func (m *Manager) loadServiceState(id string) (ServiceState, error) {
	var s ServiceState
	if !serviceKey.MatchString(id) || id == "jeedom" {
		return s, errors.New("identifiant de service invalide")
	}
	if err := atomicfile.ReadJSON(m.serviceStatePath(id), &s); err != nil {
		return s, err
	}
	raw, err := hex.DecodeString(s.ID)
	if err != nil || len(raw) != 16 {
		return s, errors.New("état de service invalide")
	}
	if err = s.Current.validate(id); err != nil {
		return s, err
	}
	if s.Pending != nil {
		if err = s.Pending.validate(id); err != nil {
			return s, err
		}
		if s.Removed {
			return s, errors.New("service retiré avec opération en attente")
		}
	}
	for key, ready := range s.PreparedVolumes {
		if !ready || !serviceKey.MatchString(key) {
			return s, errors.New("état du stockage de service invalide")
		}
	}
	err = s.migrate()
	return s, err
}
func serviceMemberSpec(s ServiceState, plan ServicePlan, i int) docker.Create {
	d := plan.portDefinition()
	spec := s.Resources.spec(d, d.Containers[i], s.ID, plan.Members[i].PinnedImage, plan.JeedomRoot, plan.Parameters)
	if plan.DeviceGroup != "" {
		spec.HostConfig.GroupAdd = []string{plan.DeviceGroup}
	}
	return spec
}
func validateServiceContainer(actual docker.Container, s ServiceState, plan ServicePlan, i int) error {
	c, member := plan.Definition.Containers[i], plan.Members[i]
	name := s.Resources.Containers[c.ID]
	if !containerIDPattern.MatchString(actual.ID) {
		return conflict("conteneur de service", name)
	}
	return validateOwnedContainer(actual, "conteneur de service", name, s.ID, serviceRole(plan.Definition, c), member.PinnedImage, member.ImageID, member.ContainerID, serviceMemberSpec(s, plan, i).HostConfig.Mounts)
}

// validateOwnedContainer limite la reconnaissance d’un conteneur géré à ce
// qui prouve sa propriété : ID enregistré (nom pendant la création), labels, image épinglée
// et volumes de données nommés à leur emplacement. Les autres réglages
// (utilisateur, commande, réseau, ports, redémarrage, journaux, permissions,
// environnement, montages hôte ou tmpfs) peuvent avoir été modifiés hors
// Jeehost sans bloquer les actions : une recréation les rétablit.
func validateOwnedContainer(actual docker.Container, kind, name, id, role, pinned, imageID, containerID string, mounts []docker.VolumeMount) error {
	if !matchesContainer(actual, name, containerID) || !owned(actual.Config.Labels, id, role) || actual.Config.Image != pinned || actual.Image != imageID {
		return conflict(kind, name)
	}
	for _, expected := range mounts {
		if expected.Type != "volume" {
			continue
		}
		if !slices.ContainsFunc(actual.Mounts, func(m docker.Mount) bool {
			return m.Type == "volume" && m.Destination == expected.Target && m.Name == expected.Source
		}) {
			return conflict("stockage du conteneur", name)
		}
	}
	return nil
}

// pullPinnedImage résout la référence suivie vers le digest de la plateforme,
// télécharge exactement ce digest puis vérifie l’image locale obtenue.
func (m *Manager) pullPinnedImage(ctx context.Context, e Engine, p *tasks.Progress, reference, repository, invalidDigest, incompatible string) (string, docker.Image, error) {
	manifest, err := m.resolveUpdateImage(ctx, e, reference)
	if err != nil {
		return "", docker.Image{}, err
	}
	if !digestPattern.MatchString(manifest.Digest) {
		return "", docker.Image{}, errors.New(invalidDigest)
	}
	pinned := repository + "@" + manifest.Digest
	if err = e.Pull(ctx, pinned, m.Arch, p.Update); err != nil {
		return "", docker.Image{}, err
	}
	image, err := e.InspectImage(ctx, pinned)
	if err != nil {
		return "", docker.Image{}, err
	}
	if image.Os != "linux" || image.Architecture != m.Arch || !manifest.MatchesImageID(image.ID) {
		return "", docker.Image{}, errors.New(incompatible)
	}
	return pinned, image, nil
}
func (m *Manager) validateServiceResources(ctx context.Context, e Engine, s *ServiceState, plan ServicePlan, create, imageUpdate bool) error {
	d := plan.Definition
	if d.usesJeedomStorage() || d.hasSerialDevice() {
		actual := plan
		var previous *ServicePlan
		if imageUpdate {
			previous = &plan
		}
		if err := m.prepareServiceHostResources(ctx, e, &actual, previous); err != nil {
			return err
		}
		if actual.JeedomRoot != plan.JeedomRoot || actual.DeviceGroup != plan.DeviceGroup {
			return errors.New("stockage Jeedom ou groupe du périphérique modifié ; reconfigurez le service")
		}
	}
	volumes := map[string]bool{}
	needNetwork := false
	for _, c := range d.Containers {
		if c.Network != "host" {
			needNetwork = true
		}
		for _, mount := range c.Mounts {
			if !mount.enabled(plan.Parameters) {
				continue
			}
			if mount.Type == "bind" {
				if err := validateServiceBindMount(plan.JeedomRoot, mount.Source); err != nil {
					return err
				}
			}
			if mount.Type == "volume" {
				volumes[mount.Source] = true
			}
		}
	}
	for key := range volumes {
		name := s.Resources.Volumes[key]
		v, err := e.Volume(ctx, name)
		if errors.Is(err, docker.ErrNotFound) && create && !s.PreparedVolumes[key] {
			if err = e.CreateVolume(ctx, name, labels(s.ID, serviceVolumeRole(d, key))); err != nil {
				return err
			}
			v, err = e.Volume(ctx, name)
		}
		if err != nil {
			return fmt.Errorf("volume %s indisponible ; données conservées : %w", name, err)
		}
		if v.Name != name || v.Driver != "local" || len(v.Options) != 0 || !owned(v.Labels, s.ID, serviceVolumeRole(d, key)) {
			return conflict("volume", name)
		}
		if s.PreparedVolumes == nil {
			s.PreparedVolumes = map[string]bool{}
		}
		s.PreparedVolumes[key] = true
	}
	if needNetwork {
		n, ok := e.(serviceNetworkEngine)
		if !ok {
			return errors.New("gestion des réseaux Docker indisponible")
		}
		name := s.Resources.Network
		network, err := n.Network(ctx, name)
		if errors.Is(err, docker.ErrNotFound) && create {
			if err = n.CreateNetwork(ctx, name, labels(s.ID, "service-"+d.ID+"-network")); err != nil {
				return err
			}
			network, err = n.Network(ctx, name)
		}
		if err != nil {
			return err
		}
		if network.Name != name || network.Driver != "bridge" || network.Internal || !owned(network.Labels, s.ID, "service-"+d.ID+"-network") {
			return conflict("réseau", name)
		}
	}
	return nil
}
func serviceContainers(ctx context.Context, e Engine, s ServiceState) (map[string]docker.Container, error) {
	result := map[string]docker.Container{}
	plans := []ServicePlan{s.Current}
	if s.Pending != nil {
		plans = append(plans, *s.Pending)
	}
	names := map[string]string{}
	for _, plan := range plans {
		for _, c := range plan.Definition.Containers {
			names[s.Resources.Containers[c.ID]] = c.ID
		}
	}
	for name, key := range names {
		c, err := s.container(ctx, e, key)
		if errors.Is(err, docker.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		recognized := false
		for _, plan := range plans {
			for i := range plan.Members {
				if plan.Members[i].Key == key && validateServiceContainer(c, s, plan, i) == nil {
					recognized = true
				}
			}
		}
		if !recognized {
			return nil, conflict("conteneur", name)
		}
		result[name] = c
	}
	return result, nil
}
func (m *Manager) ServiceWork(definition ServiceManifest, action string, request ServiceRequest) tasks.Work {
	return func(ctx context.Context, p *tasks.Progress) error {
		if err := definition.Validate(); err != nil {
			return err
		}
		if err := ValidateServiceRequest(definition, action, request); err != nil {
			return err
		}
		if m.Reason != "" {
			return errors.New(m.Reason)
		}
		slot := m.observation(definition.ID)
		slot.mu.Lock()
		defer slot.mu.Unlock()
		slot.operation.Store(&ServiceOperation{Action: action, TaskID: p.ID()})
		defer slot.operation.Store(nil)
		ctx, cancel := context.WithTimeout(ctx, 35*time.Minute)
		defer cancel()
		e, err := m.serviceEngine(ctx)
		if err != nil {
			return err
		}
		defer e.Close()
		s, err := m.loadServiceState(definition.ID)
		fresh := errors.Is(err, os.ErrNotExist)
		if err != nil && !fresh {
			return err
		}
		if !fresh && request.ApplyDefinition && !sameServiceMembers(s.Current.Definition, definition) {
			return ErrServiceDefinitionConflict
		}
		if fresh && action != "install" {
			return errors.New("installez d’abord le service")
		}
		// Un service retiré ne doit jamais être recréé implicitement depuis son
		// ancienne description : seuls la réinstallation et les arrêts/retraits
		// sans effet restent admis, avant tout téléchargement ou écriture.
		if !fresh && s.Removed && !slices.Contains([]string{"install", "stop", "remove"}, action) {
			return errors.New("service retiré ; réinstallez-le")
		}
		if fresh {
			id, err := newID()
			if err != nil {
				return err
			}
			s = ServiceState{SchemaVersion: 2, ID: id}
			s.Resources.extend(definition, defaultServicePrefix)
			// Reject a foreign container/volume/network before downloading anything.
			for _, c := range definition.Containers {
				if _, err := e.Container(ctx, s.Resources.Containers[c.ID]); !errors.Is(err, docker.ErrNotFound) {
					if err != nil {
						return err
					}
					return conflict("conteneur", s.Resources.Containers[c.ID])
				}
				for _, v := range c.Mounts {
					if v.Type == "volume" {
						if _, err := e.Volume(ctx, s.Resources.Volumes[v.Source]); !errors.Is(err, docker.ErrNotFound) {
							if err != nil {
								return err
							}
							return conflict("volume", s.Resources.Volumes[v.Source])
						}
					}
				}
			}
			for _, c := range definition.Containers {
				if c.Network != "host" {
					n, ok := e.(serviceNetworkEngine)
					if !ok {
						return errors.New("gestion des réseaux Docker indisponible")
					}
					if _, err := n.Network(ctx, s.Resources.Network); !errors.Is(err, docker.ErrNotFound) {
						if err != nil {
							return err
						}
						return conflict("réseau", s.Resources.Network)
					}
					break
				}
			}
		} else if (!s.Removed || action != "install") && !request.ApplyDefinition {
			installed := s.Current.Definition
			if action == "configure" && s.Pending == nil {
				installed = serviceWithParameterMetadata(installed, definition)
				if err := installed.Validate(); err != nil {
					return err
				}
			}
			definition = installed
		}
		existing := map[string]docker.Container{}
		if !fresh {
			existing, err = serviceContainers(ctx, e, s)
			if err != nil {
				return err
			}
		}
		if s.Pending != nil {
			if !slices.Contains([]string{"install", "update", "recreate", "configure", "stop", "remove"}, action) {
				return errors.New("remplacement en attente ; reprenez la création ou mise à jour")
			}
			if request.ApplyDefinition || len(request.Parameters) > 0 || len(request.Versions) > 0 || request.Version != "" || request.Image != "" || request.Ports != nil {
				return errors.New("remplacement en attente ; reprenez sans nouvelle cible ni paramètres")
			}
		}
		if action == "stop" || action == "remove" {
			if fresh {
				return errors.New("service absent")
			}
			stopping := definition
			if s.Pending != nil {
				stopping = s.Pending.Definition
			}
			for i := len(stopping.Containers) - 1; i >= 0; i-- {
				c, ok := existing[s.Resources.Containers[stopping.Containers[i].ID]]
				if !ok {
					continue
				}
				if err = e.Stop(ctx, c.ID); err != nil {
					return err
				}
				if action == "remove" {
					if err = e.RemoveContainer(ctx, c.ID); err != nil {
						return err
					}
				}
			}
			if action == "remove" {
				s.Removed = true
				if s.Pending != nil {
					s.Current = *s.Pending
					s.Current.PreviousIDs = nil
					s.Pending = nil
				}
				for i := range s.Current.Members {
					s.Current.Members[i].ContainerID = ""
				}
				return atomicfile.WriteJSON(m.serviceStatePath(definition.ID), s)
			}
			return nil
		}
		if action == "start" || action == "restart" {
			if len(existing) != len(definition.Containers) {
				return errors.New("conteneur absent ; recréez le service")
			}
			if err = m.validateServiceResources(ctx, e, &s, s.Current, false, false); err != nil {
				return err
			}
			// Restart as a group to respect dependency order.
			if action == "restart" {
				for i := len(definition.Containers) - 1; i >= 0; i-- {
					if err = e.Stop(ctx, existing[s.Resources.Containers[definition.Containers[i].ID]].ID); err != nil {
						return err
					}
				}
			}
			for i, c := range definition.Containers {
				if err = e.Start(ctx, existing[s.Resources.Containers[c.ID]].ID); err != nil {
					return err
				}
				if err = m.waitServiceContainer(ctx, e, s, s.Current, i); err != nil {
					return err
				}
			}
			return nil
		}
		if action == "install" && !fresh && !s.Removed && s.Pending == nil && len(existing) == len(definition.Containers) {
			return errors.New("service déjà installé ; utilisez configurer ou recréer")
		}
		if s.Pending == nil {
			values := request.Parameters
			if !fresh {
				values = map[string]string{}
				for _, parameter := range definition.Parameters {
					if v, ok := s.Current.Parameters[parameter.ID]; ok {
						values[parameter.ID] = v
					}
				}
				for k, v := range request.Parameters {
					values[k] = v
				}
			}
			values, err = definition.Values(values)
			if err != nil {
				return err
			}
			target := ServicePlan{Definition: definition, Parameters: values, PreviousIDs: map[string]string{}}
			target.Definition.Containers = slices.Clone(definition.Containers)
			var previous *ServicePlan
			if action == "update" && !request.ApplyDefinition {
				previous = &s.Current
			}
			if err = m.prepareServiceHostResources(ctx, e, &target, previous); err != nil {
				return err
			}
			target.Ports = map[string][]ServicePort{}
			if !fresh && !(s.Removed && action == "install") {
				for key, bindings := range s.Current.Ports {
					target.Ports[key] = slices.Clone(bindings)
				}
			}
			for key, bindings := range request.Ports {
				target.Ports[key] = slices.Clone(bindings)
			}
			if _, err := serviceWithPorts(definition, values, target.Ports); err != nil {
				return err
			}
			// Carry a validated Docker rename into the next creation plan.
			for key, name := range s.Resources.Containers {
				if c, ok := existing[name]; ok {
					actual := strings.TrimPrefix(c.Name, "/")
					s.Resources.Containers[key] = actual
					target.PreviousIDs[actual] = c.ID
				}
			}
			for i, c := range definition.Containers {
				member := ServiceMember{Key: c.ID, Reference: c.Image}
				if !fresh {
					for _, previous := range s.Current.Members {
						if previous.Key == c.ID && Repository(previous.Reference) == Repository(c.Image) {
							member = previous
							member.ContainerID = ""
							break
						}
					}
				}
				oldMember := member
				if request.ApplyDefinition && !fresh && c.Image != s.Current.Definition.Containers[i].Image {
					member.Reference = c.Image
				}
				version := request.Versions[c.ID]
				if request.Version != "" {
					version = request.Version
				}
				member.Reference, err = ImageReference(member.Reference, version)
				if err != nil {
					return err
				}
				if action == "revert" && request.Container == c.ID {
					previous, err := findPreviousImage(member.ImageHistory, request.Image)
					if err != nil {
						return err
					}
					if _, err = m.preparePreviousImage(ctx, e, previous, p); err != nil {
						return err
					}
					old := PreviousImage{oldMember.Reference, oldMember.PinnedImage, oldMember.ImageID}
					member.Reference, member.PinnedImage, member.ImageID = previous.Reference, previous.PinnedImage, previous.ImageID
					member.ImageHistory = rememberImage(member.ImageHistory, old, member.PinnedImage)
				} else if fresh || member.PinnedImage == "" || action == "update" || (s.Removed && action == "install") || version != "" || member.Reference != oldMember.Reference {
					if err = p.Step("Téléchargement de l’image : " + definition.Name + " / " + c.ID); err != nil {
						return err
					}
					pinned, image, err := m.pullPinnedImage(ctx, e, p, member.Reference, Repository(c.Image), "digest du service invalide", "image de service incompatible")
					if err != nil {
						return err
					}
					target.Definition.Containers[i].Mounts = serviceImageMounts(c, image)
					if oldMember.PinnedImage != "" {
						member.ImageHistory = rememberImage(member.ImageHistory, PreviousImage{oldMember.Reference, oldMember.PinnedImage, oldMember.ImageID}, pinned)
					}
					member.PinnedImage, member.ImageID = pinned, image.ID
				} else {
					image, err := m.preparePreviousImage(ctx, e, PreviousImage{member.Reference, member.PinnedImage, member.ImageID}, p)
					if err != nil {
						return err
					}
					if request.ApplyDefinition {
						target.Definition.Containers[i].Mounts = serviceImageMounts(c, image)
					}
				}
				target.Members = append(target.Members, member)
			}
			s.Resources.extend(target.Definition, defaultServicePrefix)
			if err := target.validate(definition.ID); err != nil {
				return err
			}
			if err := m.checkServicePorts(target, existing); err != nil {
				return err
			}
			if fresh {
				s.Current = target
			}
			s.Removed = false
			s.Pending = &target
			if err := s.migrate(); err != nil {
				return err
			}
			// All platform images and the complete target are durable before stopping.
			if err = atomicfile.WriteJSON(m.serviceStatePath(definition.ID), s); err != nil {
				return err
			}
		}
		target := s.Pending
		if err = m.validateServiceResources(ctx, e, &s, *target, true, action == "update"); err != nil {
			return err
		}
		if err = atomicfile.WriteJSON(m.serviceStatePath(definition.ID), s); err != nil {
			return err
		}
		// Preflight all members before the first stop; then reconcile each member.
		existing, err = serviceContainers(ctx, e, s)
		if err != nil {
			return err
		}
		for i := len(target.Definition.Containers) - 1; i >= 0; i-- {
			name := s.Resources.Containers[target.Definition.Containers[i].ID]
			c, ok := existing[name]
			if !ok {
				continue
			}
			// La validation ne compare pas la configuration : PreviousIDs
			// garantit qu’un conteneur antérieur au plan est toujours
			// recréé, même avec la même image ; seuls ceux créés pour ce
			// plan sont conservés lors d’une reprise.
			if validateServiceContainer(c, s, *target, i) == nil && target.PreviousIDs[name] != c.ID {
				continue
			}
			if err = e.Stop(ctx, c.ID); err != nil {
				return err
			}
			if err = e.RemoveContainer(ctx, c.ID); err != nil {
				return err
			}
			delete(existing, name)
		}
		for i, c := range target.Definition.Containers {
			name := s.Resources.Containers[c.ID]
			actual, ok := existing[name]
			if !ok {
				if err = p.Step("Création : " + definition.Name + " / " + c.ID); err != nil {
					return err
				}
				id, err := e.CreateContainer(ctx, name, serviceMemberSpec(s, *target, i))
				if err != nil {
					return err
				}
				if !containerIDPattern.MatchString(id) {
					return errors.New("identifiant Docker créé invalide")
				}
				target.Members[i].ContainerID = id
				if err = atomicfile.WriteJSON(m.serviceStatePath(definition.ID), s); err != nil {
					return err
				}
				actual, err = e.Container(ctx, name)
				if err != nil {
					return err
				}
			}
			if err = validateServiceContainer(actual, s, *target, i); err != nil {
				return err
			}
			if target.Members[i].ContainerID == "" {
				target.Members[i].ContainerID = actual.ID
				if err = atomicfile.WriteJSON(m.serviceStatePath(definition.ID), s); err != nil {
					return err
				}
			}
			if err = e.Start(ctx, actual.ID); err != nil {
				return err
			}
			if err = m.waitServiceContainer(ctx, e, s, *target, i); err != nil {
				return err
			}
		}
		target.PreviousIDs = nil
		s.Current = *target
		s.Pending = nil
		if err = atomicfile.WriteJSON(m.serviceStatePath(definition.ID), s); err != nil {
			return err
		}
		return p.Step(definition.Name + " démarré ; données conservées")
	}
}
func (m *Manager) waitServiceContainer(ctx context.Context, e Engine, s ServiceState, plan ServicePlan, i int) error {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	for {
		actual, err := s.container(ctx, e, plan.Members[i].Key)
		if err != nil {
			return err
		}
		if err = validateServiceContainer(actual, s, plan, i); err != nil {
			return err
		}
		if !actual.State.Running || actual.State.Restarting || actual.State.Paused || actual.State.Health.Status == "unhealthy" {
			return errors.New("conteneur du service en échec au démarrage ; consultez ses journaux")
		}
		if actual.State.Health.Status != "starting" {
			return nil
		}
		interval := m.PollInterval
		if interval <= 0 {
			interval = time.Second
		}
		select {
		case <-ctx.Done():
			return errors.New("contrôle de santé du service expiré")
		case <-time.After(interval):
		}
	}
}

// containerStatus traduit l’état Docker en libellé commun aux services :
// redémarrage puis pause l’emportent sur l’exécution.
func containerStatus(c docker.Container) string {
	switch {
	case c.State.Restarting:
		return "restarting"
	case c.State.Paused:
		return "paused"
	case c.State.Running:
		return "running"
	}
	return c.State.Status
}
func (m *Manager) ServiceStatus(ctx context.Context, d ServiceManifest) ServiceStatus {
	return m.serviceStatus(ctx, nil, d)
}

// serviceStatus utilise le moteur partagé s’il est fourni, sans le fermer.
func (m *Manager) readServiceStatus(ctx context.Context, shared Engine, d ServiceManifest) ServiceStatus {
	r := ServiceStatus{ID: d.ID, Name: d.Name, Status: "not-installed", Image: d.Containers[0].Image, ConfigReady: d.JeedomConfig == ""}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	s, err := m.loadServiceState(d.ID)
	if errors.Is(err, os.ErrNotExist) {
		if d.JeedomConfig != "" {
			plan := ServicePlan{Definition: d}
			e := shared
			if e == nil {
				e, err = m.serviceEngine(ctx)
				if err != nil {
					r.Status, r.Error = "unavailable", err.Error()
					return r
				}
				defer e.Close()
			}
			r.ConfigReady = m.prepareServiceHostResources(ctx, e, &plan, nil) == nil
		}
		return r
	}
	if err != nil {
		r.Status, r.Error = "conflict", err.Error()
		return r
	}
	if s.Current.Definition.JeedomConfig != "" {
		r.ConfigReady = checkServiceConfig(s.Current.JeedomRoot, s.Current.Definition.JeedomConfig) == nil
	}
	r.Parameters = map[string]string{}
	for _, parameter := range s.Current.Definition.Parameters {
		if parameter.Type != "secret" {
			r.Parameters[parameter.ID] = s.Current.Parameters[parameter.ID]
		}
	}
	r.Ports = editableServicePorts(s.Current.Definition, s.Current.Parameters, s.Current.Ports)
	r.Volumes, r.JeedomPaths = s.storage()
	r.Installed = !s.Removed
	r.Pending = s.Pending != nil
	r.Removed = s.Removed
	r.Image = s.Current.Members[0].Reference
	r.PinnedImage = s.Current.Members[0].PinnedImage
	if s.Removed {
		return r
	}
	e := shared
	if e == nil {
		e, err = m.serviceEngine(ctx)
		if err != nil {
			r.Status, r.Error = "unavailable", err.Error()
			return r
		}
		defer e.Close()
	}
	all, err := serviceContainers(ctx, e, s)
	if err != nil {
		r.Status, r.Error = "conflict", err.Error()
		return r
	}
	r.Status = "running"
	// Les membres, ports et volumes sont indexés sur la description installée,
	// relue sous verrou ; la description du catalogue reçue en argument peut
	// avoir changé entre-temps et ne doit jamais servir d’index.
	installed := s.Current.Definition
	volumes := map[string]string{}
	for key, name := range r.Volumes {
		volumes[name] = serviceVolumeRole(installed, key)
	}
	if len(volumes) > 0 {
		r.Disk = m.volumeResources(s.ID, volumes)
	}
	for i, c := range installed.Containers {
		member := s.Current.Members[i]
		spec := serviceMemberSpec(s, s.Current, i)
		cs := ServiceContainerStatus{ID: c.ID, Name: s.Resources.Containers[c.ID], Status: "missing", Image: member.Reference, PinnedImage: member.PinnedImage, ImageHistory: member.ImageHistory, Network: spec.HostConfig.NetworkMode, Ports: resolvedServicePorts(s.Current.portDefinition().Containers[i], s.Current.Parameters)}
		if actual, ok := all[cs.Name]; ok {
			cs.StartedAt = actual.State.StartedAt
			cs.ContainerID = actual.ID
			cs.Name = strings.TrimPrefix(actual.Name, "/")
			cs.Status = containerStatus(actual)
			if s.Pending != nil {
				for j, target := range s.Pending.Definition.Containers {
					if target.ID == c.ID && s.Pending.PreviousIDs[s.Resources.Containers[c.ID]] != actual.ID && validateServiceContainer(actual, s, *s.Pending, j) == nil {
						cs.Image = s.Pending.Members[j].Reference
						cs.PinnedImage = s.Pending.Members[j].PinnedImage
						cs.Ports = resolvedServicePorts(s.Pending.portDefinition().Containers[j], s.Pending.Parameters)
						cs.Network = serviceMemberSpec(s, *s.Pending, j).HostConfig.NetworkMode
					}
				}
			}
			if cs.Status == "running" {
				resources, err := e.Stats(ctx, actual.ID)
				if err == nil {
					cs.Resources = &resources
				} else {
					r.ResourcesError = "Mesures CPU/RAM temporairement indisponibles"
				}
			}
		}
		if cs.Status != "running" {
			r.Status = "partial"
		}
		r.Containers = append(r.Containers, cs)
	}
	if len(r.Containers) == 1 {
		r.Status = r.Containers[0].Status
		r.Resources = r.Containers[0].Resources
		r.ImageHistory = r.Containers[0].ImageHistory
	}
	if s.Pending != nil {
		r.Status = "pending"
	}
	return r
}
func (m *Manager) ServiceLogSnapshot(ctx context.Context, id, member string, before ...string) (logs.Snapshot, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	l, err := lock.AcquireRead(m.Tasks.LockPath)
	if err != nil {
		return logs.Snapshot{}, err
	}
	defer l.Close()
	s, err := m.loadServiceState(id)
	if err != nil {
		return logs.Snapshot{}, err
	}
	e, err := m.serviceEngine(ctx)
	if err != nil {
		return logs.Snapshot{}, err
	}
	defer e.Close()
	all, err := serviceContainers(ctx, e, s)
	if err != nil {
		return logs.Snapshot{}, err
	}
	for _, c := range s.Current.Definition.Containers {
		if member == "" || member == c.ID {
			actual, ok := all[s.Resources.Containers[c.ID]]
			if !ok {
				return logs.Snapshot{}, docker.ErrNotFound
			}
			return readDockerLogs(ctx, e, actual, before)
		}
	}
	return logs.Snapshot{}, errors.New("conteneur de service inconnu")
}

func serviceImageMounts(c ServiceContainer, image docker.Image) []ServiceMount {
	mounts := slices.Clone(c.Mounts)
	for _, declared := range slices.Sorted(maps.Keys(image.Config.Volumes)) {
		target := filepath.Clean(declared)
		if slices.ContainsFunc(mounts, func(m ServiceMount) bool { return m.Target == target }) {
			continue
		}
		// A stable managed name preserves data across the next replacement.
		mounts = append(mounts, ServiceMount{Type: "volume", Source: serviceImageVolumeKey(c.ID, target), Target: target})
	}
	return mounts
}

func serviceImageVolumeKey(container, target string) string {
	sum := sha256.Sum256([]byte(container + "\x00" + target))
	return "image-" + hex.EncodeToString(sum[:13])
}

// Probe only newly published ports. Existing recognized bindings belong to the
// old service and are released by the replacement. Docker rechecks on start.
func (m *Manager) checkServicePorts(plan ServicePlan, existing map[string]docker.Container) error {
	if m.CheckServicePorts != nil {
		return m.CheckServicePorts(plan, existing)
	}
	type port struct{ address, number, protocol string }
	old := map[port]bool{}
	for _, c := range existing {
		if !c.State.Running {
			continue
		}
		for key, bindings := range c.HostConfig.PortBindings {
			_, protocol, _ := strings.Cut(key, "/")
			for _, binding := range bindings {
				old[port{binding.HostIP, binding.HostPort, protocol}] = true
			}
		}
	}
	for _, c := range plan.portDefinition().Containers {
		for _, p := range resolvedServicePorts(c, plan.Parameters) {
			address := p.Address
			if address == "" {
				address = "127.0.0.1"
			}
			protocol := p.Protocol
			if protocol == "" {
				protocol = "tcp"
			}
			number := expandService(p.Host, plan.Parameters)
			ownedBinding := false
			for binding := range old {
				if binding.number == number && binding.protocol == protocol && serviceAddressesOverlap(binding.address, address) {
					ownedBinding = true
				}
			}
			if ownedBinding {
				continue
			}
			endpoint := net.JoinHostPort(address, number)
			if protocol == "udp" {
				connection, err := net.ListenPacket("udp", endpoint)
				if err != nil {
					return fmt.Errorf("port %s/%s indisponible ; service existant conservé", number, protocol)
				}
				connection.Close()
			} else {
				listener, err := net.Listen("tcp", endpoint)
				if err != nil {
					return fmt.Errorf("port %s/%s indisponible ; service existant conservé", number, protocol)
				}
				listener.Close()
			}
		}
	}
	return nil
}

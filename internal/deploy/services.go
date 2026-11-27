package deploy

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/jeedom/jeego/internal/logs"
	"github.com/jeedom/jeego/internal/tasks"
)

type ServiceDefinition struct {
	SetupHint     string                                               `json:"setup_hint,omitempty"`
	ContainerLogs func(context.Context, string) (logs.Snapshot, error) `json:"-"`
	ID            string                                               `json:"id"`
	Name          string                                               `json:"name,omitempty"`
	Error         string                                               `json:"error,omitempty"`
	Definition    *ServiceManifest                                     `json:"definition,omitempty"`
	Actions       []string                                             `json:"actions"`
	Status        func(context.Context) ServiceStatus                  `json:"-"`
	Work          func(string) tasks.Work                              `json:"-"`
	Prepare       func(string, ServiceRequest) (tasks.Work, error)     `json:"-"`
	Logs          func(context.Context) (string, error)                `json:"-"`
	// observe partage le moteur Docker ouvert par ObserveServiceCatalog.
	observe func(context.Context, Engine) ServiceStatus
}

var mosquittoActions = []string{"install", "start", "stop", "restart", "recreate", "update", "remove", "configure"}
var genericServiceActions = append(slices.Clone(mosquittoActions), "revert")

func ValidateServiceRequest(d ServiceManifest, action string, r ServiceRequest) error {
	if !slices.Contains(genericServiceActions, action) {
		return errors.New("action de service inconnue")
	}
	if r.ApplyDefinition && (d.Owner == "" || d.Integration != "" || action != "update" && action != "configure") {
		return errors.New("description déclarée réservée à la configuration et à la mise à jour")
	}
	if (r.Version != "" || len(r.Versions) > 0) && action != "install" && action != "update" {
		return errors.New("version réservée à l’installation et à la mise à jour")
	}
	if r.Version != "" && (len(d.Containers) != 1 || len(r.Versions) > 0) {
		return errors.New("utilisez versions avec un identifiant par conteneur")
	}
	if len(r.Parameters) > 0 && action != "install" && action != "configure" && !(d.hasSerialDevice() && action == "update") {
		return errors.New("paramètres réservés à l’installation et à la configuration")
	}
	if r.Ports != nil && action != "install" && action != "configure" {
		return errors.New("ports réservés à l’installation et à la configuration")
	}
	// Partial configuration is merged with the persisted values inside the task.
	values, err := d.values(r.Parameters, true)
	if err != nil {
		return err
	}
	if _, err := serviceWithPorts(d, values, r.Ports); err != nil {
		return err
	}
	for _, c := range d.Containers {
		v := r.Versions[c.ID]
		if r.Version != "" {
			v = r.Version
		}
		if _, err := ImageReference(c.Image, v); err != nil {
			return err
		}
	}
	for key := range r.Versions {
		if !slices.ContainsFunc(d.Containers, func(c ServiceContainer) bool { return c.ID == key }) {
			return errors.New("conteneur inconnu dans versions")
		}
	}
	if action == "revert" {
		if r.Image == "" {
			return errors.New("image de l’historique requise")
		}
		if (d.Integration != "mqtt2" || r.Container != "") && !slices.ContainsFunc(d.Containers, func(c ServiceContainer) bool { return c.ID == r.Container }) {
			return errors.New("conteneur de l’historique requis")
		}
	} else if r.Image != "" || r.Container != "" {
		return errors.New("image et conteneur réservés au retour arrière")
	}
	return nil
}
func PrepareServiceWork(service ServiceDefinition, action string, request ServiceRequest) (tasks.Work, error) {
	if !slices.Contains(service.Actions, action) {
		return nil, errors.New("action de service inconnue")
	}
	if service.Prepare != nil {
		return service.Prepare(action, request)
	}
	if request.ApplyDefinition || len(request.Parameters) > 0 || request.Version != "" || len(request.Versions) > 0 || request.Image != "" || request.Container != "" || request.Ports != nil {
		return nil, errors.New("paramètres non pris en charge")
	}
	return service.Work(action), nil
}

// Parameter labels and validation follow the trusted catalogue while container
// specifications and private values stay owned by the saved deployment. Only
// an explicit configure action persists the updated validation in a new plan.
func serviceWithParameterMetadata(installed, current ServiceManifest) ServiceManifest {
	installed.Parameters = slices.Clone(installed.Parameters)
	for i, parameter := range installed.Parameters {
		for _, candidate := range current.Parameters {
			if parameter.ID == candidate.ID && parameter.Type == candidate.Type {
				installed.Parameters[i].Label = candidate.Label
				installed.Parameters[i].Hidden = candidate.Hidden
				installed.Parameters[i].Pattern = candidate.Pattern
			}
		}
	}
	return installed
}

func (m *Manager) Services() []ServiceDefinition {
	definitions, catalogErr := loadServiceManifests(m.ServiceCatalogPath)
	registered, err := m.registeredServiceManifests()
	catalogErr = errors.Join(catalogErr, err)
	// The saved manifest remains authoritative for existing resources. Removing
	// a local file must not make its deployed containers unmanageable.
	byID := map[string]int{}
	for i, d := range definitions {
		byID[d.ID] = i
	}
	registeredDefinitions := map[string]ServiceManifest{}
	for _, d := range registered {
		if _, exists := byID[d.ID]; exists {
			catalogErr = errors.Join(catalogErr, ErrServiceDefinitionConflict)
			continue
		}
		byID[d.ID] = len(definitions)
		definitions = append(definitions, d)
		registeredDefinitions[d.ID] = d
	}
	if _, registered := byID["mosquitto"]; !registered {
		if _, err := os.Lstat(m.mosquittoPath()); err == nil {
			definitions = append(definitions, legacyMosquittoDefinition())
		}
	}
	entries, err := os.ReadDir(filepath.Join(filepath.Dir(m.StatePath), "services"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		catalogErr = err
	}
	for _, entry := range entries {
		if filepath.Ext(entry.Name()) != ".json" {
			continue
		}
		id := strings.TrimSuffix(entry.Name(), ".json")
		state, err := m.loadServiceState(id)
		if err != nil {
			catalogErr = err
			continue
		}
		if i, ok := byID[id]; ok {
			if !state.Removed {
				installed := serviceWithParameterMetadata(state.Current.Definition, definitions[i])
				// Reading the current form never mutates the saved deployment.
				installed.SetupHint = definitions[i].SetupHint
				installed.Containers = slices.Clone(installed.Containers)
				for j, member := range installed.Containers {
					for _, current := range definitions[i].Containers {
						if member.ID == current.ID && member.Web == nil {
							installed.Containers[j].Web = current.Web
						}
					}
				}
				definitions[i] = installed
			}
		} else {
			byID[id] = len(definitions)
			definitions = append(definitions, state.Current.Definition)
		}
	}
	result := make([]ServiceDefinition, 0, len(definitions)+1)
	for _, d := range definitions {
		service := ServiceDefinition{ID: d.ID, Name: d.Name, SetupHint: d.SetupHint, Definition: &d, Actions: slices.Clone(genericServiceActions)}
		if d.Integration == "mqtt2" {
			if d.Owner == "" {
				service.Actions = []string{"start", "stop", "restart", "remove"}
			}
			service.Status = m.MosquittoStatus
			service.observe = m.mosquittoStatus
			service.Work = m.MosquittoWork
			service.Logs = m.MosquittoLogs
			service.ContainerLogs = func(ctx context.Context, member string) (logs.Snapshot, error) {
				if member != "" && member != d.Containers[0].ID {
					return logs.Snapshot{}, errors.New("conteneur de service inconnu")
				}
				return m.LogSnapshot(ctx, "mosquitto")
			}
			service.Prepare = func(action string, r ServiceRequest) (tasks.Work, error) {
				if err := ValidateServiceRequest(d, action, r); err != nil {
					return nil, err
				}
				if action == "revert" {
					return m.MosquittoRevertWork(r.Image), nil
				}
				version := r.Version
				if v := r.Versions[d.Containers[0].ID]; v != "" {
					version = v
				}
				return m.mosquittoWork(action, version, "", r.Ports), nil
			}
		} else {
			service.Status = func(ctx context.Context) ServiceStatus { return m.ServiceStatus(ctx, d) }
			service.observe = func(ctx context.Context, e Engine) ServiceStatus { return m.serviceStatus(ctx, e, d) }
			service.Work = func(action string) tasks.Work { return m.ServiceWork(d, action, ServiceRequest{}) }
			service.Prepare = func(action string, r ServiceRequest) (tasks.Work, error) {
				definition := d
				if r.ApplyDefinition {
					definition = registeredDefinitions[d.ID]
				}
				if err := ValidateServiceRequest(definition, action, r); err != nil {
					return nil, err
				}
				return m.ServiceWork(definition, action, r), nil
			}
			service.ContainerLogs = func(ctx context.Context, member string) (logs.Snapshot, error) {
				return m.ServiceLogSnapshot(ctx, d.ID, member)
			}
			service.Logs = func(ctx context.Context) (string, error) {
				snapshot, err := m.ServiceLogSnapshot(ctx, d.ID, "")
				return snapshot.Logs, err
			}
		}
		result = append(result, service)
	}
	if catalogErr != nil {
		result = append(result, ServiceDefinition{ID: "catalog-error", Error: catalogErr.Error(), Actions: []string{}})
	}
	return result
}

// ObserveServiceCatalog uses one catalogue for both definitions and observations.
// Actions still reload current persisted state under the operation lock.
func (m *Manager) ObserveServiceCatalog(ctx context.Context) ([]ServiceDefinition, []ServiceStatus) {
	catalog := m.Services()
	result := make([]ServiceStatus, 0, len(catalog))
	// Un seul moteur négocié pour tout le relevé ; en cas d’échec, chaque
	// observation ouvre le sien et rapporte l’erreur comme auparavant.
	var shared Engine
	if len(catalog) > 0 {
		engineCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		if e, err := m.serviceEngine(engineCtx); err == nil {
			shared = e
			defer e.Close()
		}
		cancel()
	}
	for _, service := range catalog {
		if service.Error != "" {
			result = append(result, ServiceStatus{ID: service.ID, Name: "Catalogue de services", Status: "conflict", Error: service.Error})
			continue
		}
		var status ServiceStatus
		if service.observe != nil && shared != nil {
			status = service.observe(ctx, shared)
		} else {
			status = service.Status(ctx)
		}
		status.ID = service.ID
		result = append(result, status)
	}
	return catalog, result
}

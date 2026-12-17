package integration

import (
	"net/http"
	"slices"

	"github.com/jeedom/jeehost/internal/deploy"
	"github.com/jeedom/jeehost/internal/docker"
	"github.com/jeedom/jeehost/internal/metrics"
)

func (a *API) managementRoutes(route func(string, map[string]http.HandlerFunc)) {
	route("/management/storage", map[string]http.HandlerFunc{"GET": a.managementStorage})
	route("/management/storage/clean-images", map[string]http.HandlerFunc{"POST": a.managementCleanImages})
	route("/management/docker/{id}/{action}", map[string]http.HandlerFunc{"POST": a.manageDocker})
	route("/management/docker/{id}/logs", map[string]http.HandlerFunc{"GET": a.managementDockerLogs})
	route("/management", map[string]http.HandlerFunc{"GET": a.management})
	route("/management/image/{action}", map[string]http.HandlerFunc{"POST": a.imageAction})
	route("/management/services/{service}/{action}", map[string]http.HandlerFunc{"POST": a.manageService})
}

type managedService struct {
	ID                   string                    `json:"id"`
	Name                 string                    `json:"name"`
	Description          string                    `json:"description,omitempty"`
	SetupHint            string                    `json:"setup_hint,omitempty"`
	Parameters           []deploy.ServiceParameter `json:"parameters,omitempty"`
	Actions              []string                  `json:"actions"`
	Status               string                    `json:"status,omitempty"`
	Installed            bool                      `json:"installed"`
	Pending              bool                      `json:"pending"`
	CanUpdateImage       bool                      `json:"can_update_image,omitempty"`
	ImageUpdateAvailable bool                      `json:"image_update_available,omitempty"`
	Policy               *deploy.ImageUpdatePolicy `json:"policy,omitempty"`
	Resources            *metrics.Values           `json:"resources,omitempty"`
	Error                string                    `json:"error,omitempty"`
}

type managedDockerContainer struct {
	ID        string         `json:"id"`
	Name      string         `json:"name"`
	Image     string         `json:"image"`
	Status    string         `json:"status"`
	ProjectID string         `json:"project_id,omitempty"`
	Resources metrics.Values `json:"resources"`
	managedDockerActions
}

type managedDockerProject struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	managedDockerActions
}

type managedDockerActions struct {
	Actions              []string                  `json:"actions,omitempty"`
	Revision             string                    `json:"revision,omitempty"`
	ImageUpdateAvailable bool                      `json:"image_update_available,omitempty"`
	Policy               *deploy.ImageUpdatePolicy `json:"policy,omitempty"`
}

func dockerActions(actions []string, revision string) managedDockerActions {
	var result managedDockerActions
	for _, action := range actions {
		if action == "restart" || action == "update" {
			result.Actions = append(result.Actions, action)
		}
	}
	if len(result.Actions) > 0 {
		result.Revision = revision
	}
	return result
}

type managedDocker struct {
	Containers []managedDockerContainer `json:"containers"`
	Projects   []managedDockerProject   `json:"projects"`
	Error      string                   `json:"error,omitempty"`
	Busy       bool                     `json:"busy,omitempty"`
}

func standaloneImageKey(c deploy.ExternalContainer) string {
	if c.ProjectID != "" || c.Project != "" {
		return ""
	}
	return "docker:" + c.Name
}

func (d *managedDockerActions) setImageUpdate(key, revision string, images deploy.ImageUpdatesStatus) {
	check := images.Targets[key]
	d.ImageUpdateAvailable = key != "" && revision != "" && check.Identity == revision && check.Status == "available"
	d.setPolicy(key, images)
}

func (d *managedDockerActions) setPolicy(key string, images deploy.ImageUpdatesStatus) {
	if key != "" && images.Error == "" && d.Revision != "" && slices.Contains(d.Actions, "update") {
		policy := imagePolicy(images, key)
		d.Policy = &policy
	}
}

func imagePolicy(images deploy.ImageUpdatesStatus, key string) deploy.ImageUpdatePolicy {
	if policy, ok := images.Policies[key]; ok {
		return policy
	}
	return deploy.DefaultImageUpdatePolicy()
}

func projectDocker(report deploy.ExternalReport, images deploy.ImageUpdatesStatus) managedDocker {
	result := managedDocker{
		Containers: make([]managedDockerContainer, 0, len(report.Containers)),
		Projects:   make([]managedDockerProject, 0, len(report.Projects)),
		Error:      report.Error, Busy: report.Busy,
	}
	for _, c := range report.Containers {
		actions := dockerActions(c.Actions, c.Revision)
		actions.setImageUpdate(standaloneImageKey(c), c.Revision, images)
		resources := metrics.Values{}
		if !report.Busy {
			resources = managedRuntimeResources(c.Status, c.Resources)
			if c.Disk != nil {
				resources.Disk = &c.Disk.Bytes
			}
		}
		result.Containers = append(result.Containers, managedDockerContainer{
			ID: c.ID, Name: c.Name, Image: c.Image, Status: c.Status, ProjectID: c.ProjectID,
			Resources: resources, managedDockerActions: actions,
		})
	}
	for _, project := range report.Projects {
		actions := dockerActions(project.Actions, project.Revision)
		actions.setImageUpdate("compose:"+project.Name, project.Revision, images)
		result.Projects = append(result.Projects, managedDockerProject{project.ID, project.Name, actions})
	}
	return result
}

func dockerTarget(report deploy.ExternalReport, id string) (managedDockerActions, string, bool) {
	for _, c := range report.Containers {
		if c.ID == id {
			return dockerActions(c.Actions, c.Revision), standaloneImageKey(c), true
		}
	}
	for _, project := range report.Projects {
		if project.ID == id {
			return dockerActions(project.Actions, project.Revision), "compose:" + project.Name, true
		}
	}
	return managedDockerActions{}, "", false
}

func (a *API) manageDocker(w http.ResponseWriter, r *http.Request) {
	if !a.managementWritable(w) {
		return
	}
	action, id := r.PathValue("action"), r.PathValue("id")
	if action == "policy" {
		a.manageDockerPolicy(w, r, id)
		return
	}
	if action != "restart" && action != "update" {
		fail(w, 404, "unknown_action", "Action Docker inconnue")
		return
	}
	var input struct {
		Revision string `json:"revision"`
		Confirm  bool   `json:"confirm"`
	}
	if !body(w, r, &input) {
		return
	}
	request := deploy.ExternalRequest{Target: id, Revision: input.Revision, Confirm: input.Confirm}
	if err := deploy.ValidateExternalRequest(action, request); err != nil {
		fail(w, 400, "invalid_request", err.Error())
		return
	}
	report := a.options.Snapshot().Docker
	target, _, found := dockerTarget(report, id)
	if !found {
		fail(w, 404, "unknown_service", "Déploiement Docker inconnu")
		return
	}
	if report.Busy || report.Error != "" || !slices.Contains(target.Actions, action) || target.Revision != input.Revision {
		fail(w, 409, "operation_conflict", "Déploiement Docker modifié ou indisponible ; actualisez Services")
		return
	}
	a.startTask(w, "managed-docker:"+action, a.options.Installation.ExternalWork(action, request))
}

func (a *API) manageDockerPolicy(w http.ResponseWriter, r *http.Request, id string) {
	var input struct {
		Revision string `json:"revision"`
		managedPolicyInput
	}
	if !body(w, r, &input) {
		return
	}
	if input.Revision == "" {
		fail(w, 400, "invalid_request", "Révision Docker requise")
		return
	}
	policy, ok := input.policy(w)
	if !ok {
		return
	}
	m := a.options.Installation
	report := a.options.Snapshot().Docker
	target, key, found := dockerTarget(report, id)
	if !found {
		fail(w, 404, "unknown_service", "Déploiement Docker inconnu")
		return
	}
	target.setPolicy(key, m.ImageUpdatesStatus())
	if report.Busy || report.Error != "" || target.Policy == nil || target.Revision != input.Revision {
		fail(w, 409, "operation_conflict", "Déploiement Docker modifié ou indisponible ; actualisez Services")
		return
	}
	a.startTask(w, "managed-docker:policy", m.ExternalImageUpdatePolicyWork(key, input.Revision, policy))
}

func (a *API) managementDockerLogs(w http.ResponseWriter, r *http.Request) {
	source := a.dockerLogs()
	if !available(w, source != nil, "Journaux Docker indisponibles") {
		return
	}
	id := r.PathValue("id")
	if !slices.ContainsFunc(a.options.Snapshot().Docker.Containers, func(c deploy.ExternalContainer) bool { return c.ID == id }) {
		fail(w, 404, "unknown_service", "Conteneur Docker inconnu")
		return
	}
	before, err := pageQuery(w, r)
	if err != nil {
		return
	}
	if !a.acquireLogReader(w) {
		return
	}
	defer a.releaseLogReader()
	snapshot, err := source.ExternalLogs(r.Context(), id, before...)
	if err != nil {
		fail(w, 409, "service_unavailable", err.Error())
		return
	}
	snapshot = machineLogSnapshot(snapshot, len(before) > 0)
	if len(before) > 0 {
		reply(w, 200, snapshot)
	} else {
		reply(w, 200, map[string]string{"logs": snapshot.Logs})
	}
}

type managedPreviousImage struct {
	Reference   string `json:"reference"`
	PinnedImage string `json:"pinned_image"`
}

type managedImage struct {
	InstanceID       string                 `json:"instance_id,omitempty"`
	Status           string                 `json:"status"`
	Reference        string                 `json:"reference,omitempty"`
	Active           string                 `json:"active,omitempty"`
	Version          string                 `json:"version,omitempty"`
	Available        string                 `json:"available,omitempty"`
	AvailableVersion string                 `json:"available_version,omitempty"`
	CheckStatus      string                 `json:"check_status,omitempty"`
	Error            string                 `json:"error,omitempty"`
	History          []managedPreviousImage `json:"history,omitempty"`
	Pending          string                 `json:"pending,omitempty"`
	CanRestart       bool                   `json:"can_restart"`
	CanChange        bool                   `json:"can_change"`
	Resources        metrics.Values         `json:"resources"`
}

func (a *API) management(w http.ResponseWriter, r *http.Request) {
	m := a.options.Installation
	if !available(w, m != nil, "Gestion des images indisponible") {
		return
	}
	if a.options.ManagementActivity != nil {
		a.options.ManagementActivity()
	}
	snapshot := a.options.Snapshot()
	images := m.ImageUpdatesStatus()
	image := managementImage(snapshot.Jeedom, m.LatestImageStatus(snapshot.Jeedom.State, images))
	catalog := a.options.Services()
	states := make(map[string]deploy.ServiceStatus, len(snapshot.Services))
	for _, state := range snapshot.Services {
		states[state.ID] = state
	}
	services := make([]managedService, 0, len(catalog))
	for _, entry := range catalog {
		if entry.Definition == nil {
			continue
		}
		item := managedService{ID: entry.ID, Name: entry.Name, Description: entry.Definition.Description,
			SetupHint: entry.SetupHint, Actions: entry.Actions, Error: entry.Error}
		for _, parameter := range entry.Definition.Parameters {
			if !parameter.Hidden {
				item.Parameters = append(item.Parameters, parameter)
			}
		}
		if state, ok := states[entry.ID]; ok {
			item.Status, item.Installed, item.Pending = state.Status, state.Installed && !state.Removed, state.Pending
			if item.Installed && !state.ObservationBusy {
				resources := managedServiceResources(state)
				item.Resources = &resources
			}
			if state.Error != "" {
				item.Error = state.Error
			}
		}
		item.CanUpdateImage = (item.Installed || item.Pending) && slices.Contains(item.Actions, "update")
		if item.Installed {
			key := "service:" + entry.ID
			item.ImageUpdateAvailable = images.Targets[key].Status == "available"
			if images.Error == "" {
				policy := imagePolicy(images, key)
				item.Policy = &policy
			}
		}
		services = append(services, item)
	}
	reply(w, 200, struct {
		Writable      bool             `json:"writable"`
		Image         managedImage     `json:"image"`
		Docker        managedDocker    `json:"docker"`
		Services      []managedService `json:"services"`
		CheckInterval int              `json:"check_interval_hours"`
		Timezone      string           `json:"timezone"`
		WebPort       int              `json:"web_port,omitempty"`
		PolicyError   string           `json:"policy_error,omitempty"`
	}{
		Writable: !snapshot.Observation && snapshot.Jeedom.Enabled, Image: image, Services: services, Docker: projectDocker(snapshot.Docker, images),
		CheckInterval: images.CheckIntervalHours, Timezone: images.Timezone, WebPort: a.options.ManagementWebPort, PolicyError: images.Error,
	})
}

func managementImage(report deploy.Report, check *deploy.ImageStatus) managedImage {
	image := managedImage{Status: report.InstanceStatus, Error: report.Error}
	state := report.State
	if state == nil {
		return image
	}
	image.Resources = managedRuntimeResources(report.ContainerStatus, report.Resources)
	if report.Disk != nil {
		image.Resources.Disk = &report.Disk.Bytes
	}
	image.InstanceID, image.Active = state.ID, state.PinnedImage
	image.Reference, image.Version = state.Settings.Image, report.ImageVersion
	for _, previous := range state.ImageHistory {
		image.History = append(image.History, managedPreviousImage{previous.Reference, previous.PinnedImage})
	}
	image.CanChange = state.Phase == "ready" && !state.PendingStop && state.HostChange == nil && state.Reset == nil && report.ContainerStatus != "conflict"
	image.CanRestart = image.CanChange && state.ImageChange == nil && report.ContainerStatus == "running"
	if check != nil {
		image.CheckStatus = check.Status
		if check.Error != "" {
			image.Error = check.Error
		}
		image.Available, image.AvailableVersion = check.Available, check.AvailableVersion
	}
	if state.ImageChange != nil {
		image.Pending = state.ImageChange.Target
	}
	return image
}

func managedRuntimeResources(status string, resources *docker.Resources) metrics.Values {
	if status != "running" || resources == nil {
		return metrics.Values{}
	}
	return metrics.Values{CPU: resources.CPUPercent, Memory: resources.MemoryBytes}
}

func managedServiceResources(service deploy.ServiceStatus) metrics.Values {
	values := managedRuntimeResources(service.Status, service.Resources)
	if len(service.Containers) > 1 && service.Status == "running" {
		members := make([]metrics.Values, 0, len(service.Containers))
		for _, member := range service.Containers {
			members = append(members, managedRuntimeResources(member.Status, member.Resources))
		}
		values = metrics.SumResources(members)
	}
	if service.Disk != nil {
		values.Disk = &service.Disk.Bytes
	}
	return values
}

func (a *API) managementWritable(w http.ResponseWriter) bool {
	if !available(w, a.options.Installation != nil, "Gestion des images indisponible") {
		return false
	}
	report := a.options.Snapshot()
	if report.Observation {
		fail(w, 409, "observation_only", "Jeehost est en observation seule")
		return false
	}
	if !report.Jeedom.Enabled {
		fail(w, 409, "operation_unavailable", "Gestion du déploiement Jeedom indisponible")
		return false
	}
	if check := a.options.WriteAllowed; check != nil {
		if err := check(); err != nil {
			fail(w, 409, "operation_unavailable", err.Error())
			return false
		}
	}
	return true
}

func (a *API) imageAction(w http.ResponseWriter, r *http.Request) {
	if !a.managementWritable(w) {
		return
	}
	m := a.options.Installation
	switch action := r.PathValue("action"); action {
	case "check", "restart":
		if !body(w, r, &struct{}{}) {
			return
		}
		if action == "check" {
			a.startTask(w, "image-check", m.ImageCheckWork())
		} else {
			a.startTask(w, "jeedom-restart", m.ActionWork("restart", ""))
		}
	case "update", "revert":
		var input struct {
			Version    string `json:"version"`
			Image      string `json:"image"`
			Strategy   string `json:"strategy"`
			InstanceID string `json:"instance_id"`
			Confirm    bool   `json:"confirm"`
		}
		if !body(w, r, &input) {
			return
		}
		if (action == "revert") != (input.Image != "") {
			fail(w, 400, "invalid_request", "Image de l’historique requise uniquement pour un retour arrière")
			return
		}
		request := deploy.ImageTransitionRequest{Version: input.Version, Target: input.Image, Strategy: input.Strategy, InstanceID: input.InstanceID, Confirm: input.Confirm}
		if err := request.Validate(); err != nil {
			fail(w, 400, "invalid_request", err.Error())
			return
		}
		a.startTask(w, "image-"+action, m.ImageTransitionWork(request))
	default:
		fail(w, 404, "unknown_action", "Action sur l’image Jeedom inconnue")
	}
}

type managedPolicyInput struct {
	Enabled     *bool  `json:"enabled"`
	Time        string `json:"time"`
	StableHours *int   `json:"stable_hours"`
}

func (input managedPolicyInput) policy(w http.ResponseWriter) (deploy.ImageUpdatePolicy, bool) {
	if input.Enabled == nil || input.StableHours == nil {
		fail(w, 400, "invalid_request", "Indiquez l’activation, l’heure et le délai de mise à jour.")
		return deploy.ImageUpdatePolicy{}, false
	}
	policy := deploy.ImageUpdatePolicy{Enabled: *input.Enabled, Time: input.Time, StableHours: *input.StableHours}
	if err := policy.Validate(); err != nil {
		fail(w, 400, "invalid_request", err.Error())
		return deploy.ImageUpdatePolicy{}, false
	}
	return policy, true
}

func (a *API) manageService(w http.ResponseWriter, r *http.Request) {
	if !a.managementWritable(w) {
		return
	}
	id, action := r.PathValue("service"), r.PathValue("action")
	service, ok := a.service(w, id)
	if !ok {
		return
	}
	if service.Definition == nil || service.Error != "" {
		fail(w, 409, "operation_unavailable", "Service indisponible")
		return
	}
	if action == "policy" {
		var input managedPolicyInput
		if !body(w, r, &input) {
			return
		}
		policy, ok := input.policy(w)
		if !ok {
			return
		}
		a.startTask(w, "managed-service:"+id+":policy", a.options.Installation.ImageUpdatePolicyWork("service:"+id, policy))
		return
	}
	if !slices.Contains([]string{"install", "start", "restart", "stop", "update"}, action) || !slices.Contains(service.Actions, action) {
		fail(w, 404, "unknown_action", "Action de service inconnue")
		return
	}
	var input struct {
		Confirm    bool              `json:"confirm"`
		Parameters map[string]string `json:"parameters"`
	}
	if !body(w, r, &input) {
		return
	}
	if (action == "stop" || action == "update") && !input.Confirm {
		fail(w, 400, "invalid_request", "Confirmez l’interruption du service")
		return
	}
	if action != "install" && len(input.Parameters) > 0 {
		fail(w, 400, "invalid_request", "Les paramètres sont réservés à l’installation")
		return
	}
	for key := range input.Parameters {
		if !slices.ContainsFunc(service.Definition.Parameters, func(p deploy.ServiceParameter) bool { return p.ID == key && !p.Hidden }) {
			fail(w, 400, "invalid_request", "Paramètre inconnu ou réservé")
			return
		}
	}
	work, err := deploy.PrepareServiceWork(service, action, deploy.ServiceRequest{Confirm: input.Confirm, Parameters: input.Parameters})
	if err != nil {
		fail(w, 400, "invalid_request", err.Error())
		return
	}
	a.startTask(w, "managed-service:"+id+":"+action, work)
}

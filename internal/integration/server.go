// Package integration exposes the authenticated machine API on a separate local
// listener. It shares service implementations and task locks with the UI/CLI.
package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jeedom/jeehost/internal/deploy"
	"github.com/jeedom/jeehost/internal/host"
	"github.com/jeedom/jeehost/internal/lock"
	"github.com/jeedom/jeehost/internal/logaccess"
	"github.com/jeedom/jeehost/internal/logs"
	"github.com/jeedom/jeehost/internal/metrics"
	"github.com/jeedom/jeehost/internal/tasks"
)

type Snapshot struct {
	Version     string                 `json:"version"`
	Commit      string                 `json:"commit"`
	StartedAt   time.Time              `json:"started_at"`
	Observation bool                   `json:"observation"`
	Host        host.Info              `json:"host"`
	Jeedom      deploy.Report          `json:"jeedom"`
	Services    []deploy.ServiceStatus `json:"services"`
	Docker      deploy.ExternalReport  `json:"-"`
}

type Options struct {
	Sync               *SyncStore
	Settings           SettingsOptions
	Installation       *deploy.Manager
	Logs               *logaccess.Access
	Journal            journalPolicy
	Metrics            *metrics.Store
	ManagementActivity func()
	ManagementWebPort  int

	Context      context.Context
	Authenticate func(string) bool
	Snapshot     func() Snapshot
	Tasks        *tasks.Manager
	Services     func() []deploy.ServiceDefinition
	WriteAllowed func() error
	Updates      SelfUpdater

	dockerLogReader dockerLogReader
}

type API struct {
	options Options
	readers chan struct{}
}

func New(options Options) http.Handler {
	a := &API{options: options}
	if options.Logs != nil {
		a.readers = options.Logs.Readers
	} else {
		a.readers = make(chan struct{}, 4)
	}
	mux := http.NewServeMux()
	route := func(path string, methods map[string]http.HandlerFunc) {
		mux.HandleFunc("/api/v1"+path, func(w http.ResponseWriter, r *http.Request) {
			if h, ok := methods[r.Method]; ok {
				h(w, r)
				return
			}
			allowed := make([]string, 0, len(methods))
			for method := range methods {
				allowed = append(allowed, method)
			}
			slices.Sort(allowed)
			w.Header().Set("Allow", strings.Join(allowed, ", "))
			fail(w, 405, "method_not_allowed", "Méthode non prise en charge")
		})
	}
	route("/sync", map[string]http.HandlerFunc{"GET": a.syncState})
	route("/health", map[string]http.HandlerFunc{"GET": func(w http.ResponseWriter, r *http.Request) {
		reply(w, 200, map[string]string{"status": "ok", "api_version": "1"})
	}})
	route("/info", map[string]http.HandlerFunc{"GET": func(w http.ResponseWriter, r *http.Request) { reply(w, 200, a.options.Snapshot()) }})
	route("/metrics", map[string]http.HandlerFunc{"GET": a.metricsHistory})
	route("/services/catalog", map[string]http.HandlerFunc{"GET": func(w http.ResponseWriter, r *http.Request) { reply(w, 200, a.options.Services()) }})
	route("/services", map[string]http.HandlerFunc{"GET": func(w http.ResponseWriter, r *http.Request) { reply(w, 200, a.options.Snapshot().Services) }, "POST": a.install})
	route("/services/{service}", map[string]http.HandlerFunc{"GET": a.serviceStatus})
	route("/services/{service}/definition", map[string]http.HandlerFunc{"POST": a.registerService})
	route("/services/{service}/actions/{action}", map[string]http.HandlerFunc{"POST": a.action})
	route("/services/{service}/logs", map[string]http.HandlerFunc{"GET": a.logs})
	route("/tasks", map[string]http.HandlerFunc{"GET": a.taskList})
	route("/tasks/{id}", map[string]http.HandlerFunc{"GET": a.task})
	route("/update/status", map[string]http.HandlerFunc{"GET": a.updateStatus})
	route("/update/check", map[string]http.HandlerFunc{"POST": a.checkUpdate})
	route("/update", map[string]http.HandlerFunc{"POST": a.startUpdate})
	a.settingsRoutes(route)
	a.managementRoutes(route)
	a.machineLogRoutes(route)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) { fail(w, 404, "not_found", "Route inconnue") })
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		values := r.Header.Values("Authorization")
		key := ""
		if len(values) == 1 && strings.HasPrefix(values[0], "Bearer ") {
			key = strings.TrimPrefix(values[0], "Bearer ")
		}
		if key == "" || a.options.Authenticate == nil || !a.options.Authenticate(key) {
			w.Header().Set("WWW-Authenticate", `Bearer realm="jeehost"`)
			fail(w, 401, "unauthorized", "Clé API absente ou invalide")
			return
		}
		// Machine clients never need browser origin or CSRF credentials.
		if r.Header.Get("Origin") != "" || r.Header.Get("Sec-Fetch-Site") != "" {
			fail(w, 403, "browser_request", "API réservée aux appels serveur")
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func reply(w http.ResponseWriter, code int, data any) {
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(data)
}
func fail(w http.ResponseWriter, status int, code, message string) {
	reply(w, status, map[string]any{"error": map[string]string{"code": code, "message": message}})
}

func body(w http.ResponseWriter, r *http.Request, data any) bool {
	return bodyLimit(w, r, data, 256<<10)
}

func bodyLimit(w http.ResponseWriter, r *http.Request, data any, limit int64) bool {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		fail(w, 415, "unsupported_media_type", "Content-Type application/json requis")
		return false
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	raw = bytes.TrimSpace(raw)
	if err != nil || len(raw) == 0 || raw[0] != '{' {
		fail(w, 400, "invalid_request", fmt.Sprintf("Objet JSON requis, limité à %d Kio", limit>>10))
		return false
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(data) != nil || !errors.Is(d.Decode(new(any)), io.EOF) {
		fail(w, 400, "invalid_request", "Objet JSON invalide ou champs inconnus")
		return false
	}
	return true
}

func (a *API) service(w http.ResponseWriter, id string) (deploy.ServiceDefinition, bool) {
	for _, service := range a.options.Services() {
		if service.ID == id {
			return service, true
		}
	}
	fail(w, 404, "unknown_service", "Type de service inconnu")
	return deploy.ServiceDefinition{}, false
}

func (a *API) serviceStatus(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("service")
	service, ok := a.service(w, id)
	if !ok {
		return
	}
	if service.Status == nil {
		fail(w, 503, "observation_pending", "Observation du service indisponible")
		return
	}
	// Machine clients use this result to choose install/configure/start. The
	// telemetry snapshot may precede a completed task by several minutes.
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	reply(w, 200, service.Status(ctx))
}

func (a *API) install(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Type string `json:"type"`
		deploy.ServiceRequest
	}
	if !body(w, r, &request) {
		return
	}
	service, ok := a.service(w, request.Type)
	if !ok {
		return
	}
	a.start(w, service, "install", request.ServiceRequest)
}

func (a *API) registerService(w http.ResponseWriter, r *http.Request) {
	if !available(w, a.options.Installation != nil, "Gestion des services indisponible") || !a.allowServiceWrite(w) {
		return
	}
	var input struct {
		Plugin     string          `json:"plugin"`
		Owner      string          `json:"owner"`
		Definition json.RawMessage `json:"definition"`
	}
	if !body(w, r, &input) {
		return
	}
	id := r.PathValue("service")
	var err error
	switch {
	case input.Plugin != "" && input.Owner == "":
		err = a.options.Installation.RegisterPluginService(input.Plugin, id, input.Definition)
	case input.Plugin == "" && input.Owner == "core":
		err = a.options.Installation.RegisterCoreService(id, input.Definition)
	default:
		fail(w, 400, "invalid_service_owner", "Propriétaire du service invalide")
		return
	}
	if err != nil {
		switch {
		case errors.Is(err, lock.ErrBusy):
			fail(w, 409, "busy", err.Error())
		case errors.Is(err, deploy.ErrServiceDefinitionConflict):
			fail(w, 409, "service_definition_conflict", err.Error())
		default:
			fail(w, 400, "invalid_service_definition", err.Error())
		}
		return
	}
	reply(w, 200, map[string]string{"id": id})
}

func (a *API) action(w http.ResponseWriter, r *http.Request) {
	service, ok := a.service(w, r.PathValue("service"))
	if !ok {
		return
	}
	action := r.PathValue("action")
	if !slices.Contains(service.Actions, action) {
		fail(w, 400, "unsupported_action", "Action non prise en charge pour ce service")
		return
	}
	var request struct {
		deploy.ServiceRequest
	}
	if !body(w, r, &request) {
		return
	}
	if deploy.ServiceActionRequiresConfirmation(action) && !request.Confirm {
		fail(w, 400, "confirmation_required", "Confirmez l'interruption du service avec confirm:true")
		return
	}
	a.start(w, service, action, request.ServiceRequest)
}

func (a *API) start(w http.ResponseWriter, service deploy.ServiceDefinition, action string, request deploy.ServiceRequest) {
	if !slices.Contains(service.Actions, action) {
		fail(w, 400, "unsupported_action", "Action non prise en charge pour ce service")
		return
	}
	if !a.allowServiceWrite(w) {
		return
	}
	work, err := deploy.PrepareServiceWork(service, action, request)
	if err != nil {
		fail(w, 400, "invalid_request", err.Error())
		return
	}
	a.startTask(w, service.ID+"-"+action, work)
}

func (a *API) allowServiceWrite(w http.ResponseWriter) bool {
	if a.options.Snapshot().Observation {
		fail(w, 409, "observation_only", "Jeehost est en observation seule")
		return false
	}
	if a.options.WriteAllowed != nil {
		if err := a.options.WriteAllowed(); err != nil {
			fail(w, 409, "operation_unavailable", err.Error())
			return false
		}
	}
	return true
}

func (a *API) startTask(w http.ResponseWriter, kind string, work tasks.Work) {
	task, err := a.options.Tasks.Start(a.options.Context, kind, work)
	if err != nil {
		code := "operation_conflict"
		if errors.Is(err, lock.ErrBusy) {
			code = "busy"
		}
		fail(w, 409, code, err.Error())
		return
	}
	w.Header().Set("Location", "/api/v1/tasks/"+task.ID)
	reply(w, 202, task)
}

func (a *API) logs(w http.ResponseWriter, r *http.Request) {
	service, ok := a.service(w, r.PathValue("service"))
	if !ok {
		return
	}
	if service.Logs == nil {
		fail(w, 400, "unsupported_action", "Journaux indisponibles pour ce service")
		return
	}
	before, err := pageQuery(w, r)
	if err != nil {
		return
	}
	if len(before) > 0 {
		a.serviceLogPage(w, r, service.ID, before[0])
		return
	}
	if !a.acquireLogReader(w) {
		return
	}
	defer a.releaseLogReader()
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	if member := r.URL.Query().Get("container"); member != "" {
		if service.ContainerLogs == nil {
			fail(w, 400, "unsupported_action", "Sélection de conteneur indisponible")
			return
		}
		snapshot, err := service.ContainerLogs(ctx, member)
		if err != nil {
			fail(w, 409, "service_unavailable", err.Error())
			return
		}
		reply(w, 200, machineLogSnapshot(snapshot, false))
		return
	}
	text, err := service.Logs(ctx)
	if err != nil {
		fail(w, 409, "service_unavailable", err.Error())
		return
	}
	reply(w, 200, map[string]string{"logs": machineLogSnapshot(logs.Snapshot{Logs: text}, false).Logs})
}

func (a *API) taskList(w http.ResponseWriter, r *http.Request) {
	items, err := a.options.Tasks.List()
	if err != nil {
		fail(w, 500, "task_storage_error", "Historique inaccessible")
		return
	}
	truncated := len(items) > 100
	if truncated {
		items = items[:100]
	}
	reply(w, 200, map[string]any{"tasks": items, "truncated": truncated})
}

func (a *API) task(w http.ResponseWriter, r *http.Request) {
	items, err := a.options.Tasks.List()
	if err != nil {
		fail(w, 500, "task_storage_error", "Historique inaccessible")
		return
	}
	for _, item := range items {
		if item.ID == r.PathValue("id") {
			reply(w, 200, item)
			return
		}
	}
	fail(w, 404, "task_not_found", "Tâche inconnue")
}

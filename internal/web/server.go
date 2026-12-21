package web

import (
	"context"
	"crypto/rand"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/jeedom/jeehost/internal/auth"
	"github.com/jeedom/jeehost/internal/cellular"
	"github.com/jeedom/jeehost/internal/config"
	"github.com/jeedom/jeehost/internal/console"
	"github.com/jeedom/jeehost/internal/deploy"
	"github.com/jeedom/jeehost/internal/eeprom"
	"github.com/jeedom/jeehost/internal/host"
	"github.com/jeedom/jeehost/internal/lock"
	"github.com/jeedom/jeehost/internal/logaccess"
	"github.com/jeedom/jeehost/internal/metrics"
	"github.com/jeedom/jeehost/internal/network"
	"github.com/jeedom/jeehost/internal/provision"
	"github.com/jeedom/jeehost/internal/service"
	"github.com/jeedom/jeehost/internal/sshkeys"
	"github.com/jeedom/jeehost/internal/tasks"
	"github.com/jeedom/jeehost/internal/update"
	"github.com/jeedom/jeehost/internal/webtls"
)

//go:embed static/*
var assets embed.FS

type Status struct {
	EEPROM          *eeprom.Status             `json:"eeprom,omitempty"`
	Power           *tasks.PowerRequest        `json:"power,omitempty"`
	RebootSchedule  *rebootScheduleReport      `json:"reboot_schedule,omitempty"`
	Network         network.Report             `json:"network"`
	Cellular        *cellular.Report           `json:"cellular,omitempty"`
	Version         string                     `json:"version"`
	Commit          string                     `json:"commit"`
	StartedAt       time.Time                  `json:"started_at"`
	Host            host.Info                  `json:"host"`
	Config          config.Config              `json:"config"`
	ConfigSource    string                     `json:"config_source"`
	Observation     bool                       `json:"observation"`
	Warnings        []string                   `json:"warnings"`
	Jeedom          string                     `json:"jeedom"`
	TasksTruncated  bool                       `json:"tasks_truncated"`
	Tasks           []tasks.Task               `json:"tasks"`
	Installation    deploy.Report              `json:"installation"`
	SelfUpdate      update.WebStatus           `json:"self_update"`
	ImageUpdate     *deploy.ImageStatus        `json:"image_update,omitempty"`
	ContainerImages *deploy.ImageUpdatesStatus `json:"container_images,omitempty"`
	HostUpdate      *deploy.HostStatus         `json:"host_update,omitempty"`
	ServiceCatalog  []deploy.ServiceDefinition `json:"service_catalog,omitempty"`
	Services        []deploy.ServiceStatus     `json:"services,omitempty"`
	DockerServices  deploy.ExternalReport      `json:"docker_services"`
	LogSources      []logaccess.Source         `json:"log_sources"`
}

type Options struct {
	EEPROM        *eeprom.Manager
	InstallChrony func(context.Context, func(string) error) error
	Metrics       *metrics.Store
	Recovery      *auth.Recovery
	SSHKeys       *sshkeys.Manager
	Auth          *auth.Manager
	Console       *console.Hub
	TLS           *webtls.Provider
	Context       context.Context
	Snapshot      func() Status
	ViewActivity  func() // Authenticated web status requests only.
	Tasks         *tasks.Manager
	Updates       UpdateActions
	Installation  *deploy.Manager
	Network       *network.Manager
	Cellular      *cellular.Manager
	Host          *host.Controller
	Reboot        *host.RebootScheduler
	Logs          *logaccess.Access
	Journal       *service.JournalPolicy
}

type UpdateActions interface {
	Status() update.WebStatus
	Check(context.Context, update.Channel) error
	Start(context.Context, string, update.Channel) (update.WorkerRequest, error)
	SetAutomatic(bool) error
}

type API struct {
	consoles   *console.Hub
	logReaders chan struct{}
	options    Options
	token      string
	hostname   string
}

func New(options Options) (http.Handler, error) {
	if options.Auth == nil {
		return nil, errors.New("authentification web requise")
	}
	if options.Context == nil {
		options.Context = context.Background()
	}
	if options.InstallChrony == nil {
		options.InstallChrony = provision.DefaultMaintainer().EnsureChrony
	}
	random := make([]byte, 32)
	if _, err := rand.Read(random); err != nil {
		return nil, err
	}
	if options.Logs == nil {
		options.Logs = logaccess.New(logaccess.Catalog{Host: options.Host, Installation: options.Installation})
	}
	name, _ := os.Hostname()
	a := &API{consoles: console.New(), options: options, token: hex.EncodeToString(random), hostname: strings.ToLower(name), logReaders: options.Logs.Readers}
	if options.Console != nil {
		a.consoles = options.Console
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/health", func(w http.ResponseWriter, r *http.Request) { reply(w, 200, map[string]string{"status": "ok"}) })
	mux.HandleFunc("GET /api/v1/session", a.session)
	mux.HandleFunc("POST /api/v1/auth/login", a.login)
	mux.HandleFunc("POST /api/v1/auth/logout", a.logout)
	mux.HandleFunc("POST /api/v1/auth/password", a.changeRootPassword)
	mux.HandleFunc("POST /api/v1/auth/recovery/start", a.recoveryStart)
	mux.HandleFunc("GET /api/v1/auth/recovery/status", a.recoveryStatus)
	mux.HandleFunc("POST /api/v1/auth/recovery/finish", a.recoveryFinish)
	mux.HandleFunc("POST /api/v1/auth/recovery/cancel", a.recoveryCancel)
	mux.HandleFunc("POST /api/v1/auth/recovery/button", a.recoveryButton)
	mux.HandleFunc("GET /api/v1/ssh/keys", a.sshKeys)
	mux.HandleFunc("POST /api/v1/ssh/keys", a.sshKeyAdd)
	mux.HandleFunc("POST /api/v1/ssh/keys/generate", a.sshKeyGenerate)
	mux.HandleFunc("POST /api/v1/ssh/keys/delete", a.sshKeyDelete)
	mux.HandleFunc("POST /api/v1/console/ticket", a.consoleTicket)
	mux.HandleFunc("GET /api/v1/console/ws", a.console)
	mux.HandleFunc("GET /api/v1/tls", a.tlsInfo)
	mux.HandleFunc("GET /tls/ca.crt", a.tlsCertificate)
	mux.HandleFunc("GET /api/v1/status", a.status)
	mux.HandleFunc("GET /api/v1/metrics", a.metricsHistory)
	mux.HandleFunc("GET /api/v1/logs", a.logs)
	mux.HandleFunc("GET /api/v1/logs/retention", a.journalRetention)
	mux.HandleFunc("POST /api/v1/logs/retention", a.journalRetention)
	mux.HandleFunc("POST /api/v1/logs/retention/verbose", a.journalVerbose)
	mux.HandleFunc("GET /api/v1/logs/download", a.downloadLogs)
	mux.HandleFunc("GET /api/v1/backups", a.backups)
	mux.HandleFunc("GET /api/v1/jeedom/accounts", a.accounts)
	mux.HandleFunc("POST /api/v1/jeedom/password", a.resetPassword)
	mux.HandleFunc("GET /api/v1/backups/{name}", a.downloadBackup)
	mux.HandleFunc("GET /api/v1/tasks", func(w http.ResponseWriter, r *http.Request) {
		items, err := a.options.Tasks.List()
		if err != nil {
			fail(w, 500, err.Error())
			return
		}
		reply(w, 200, items)
	})
	mux.HandleFunc("POST /api/v1/install/full", a.installFull)
	mux.HandleFunc("POST /api/v1/docker/install", a.installDocker)
	mux.HandleFunc("POST /api/v1/reset", a.reset)
	mux.HandleFunc("POST /api/v1/jeedom/rescue", a.rescue)
	mux.HandleFunc("GET /api/v1/jeedom/rescue", a.rescue)
	mux.HandleFunc("GET /api/v1/network/status", a.networkStatus)
	mux.HandleFunc("POST /api/v1/network/internet-check", a.networkInternetCheck)
	mux.HandleFunc("POST /api/v1/network/apply", a.networkApply)
	mux.HandleFunc("POST /api/v1/network/confirm", a.networkConfirm)
	mux.HandleFunc("POST /api/v1/network/cancel", a.networkCancel)
	mux.HandleFunc("POST /api/v1/network/setup", a.networkSetup)
	mux.HandleFunc("POST /api/v1/network/setup/cancel", a.networkSetupCancel)
	mux.HandleFunc("POST /api/v1/wifi/scan", a.wifiScan)
	mux.HandleFunc("POST /api/v1/hotspot/install", a.hotspotInstall)
	mux.HandleFunc("POST /api/v1/hotspot/password", a.hotspotPassword)
	mux.HandleFunc("GET /api/v1/cellular/status", a.cellularStatus)
	mux.HandleFunc("POST /api/v1/cellular/{action}", a.cellularAction)
	mux.HandleFunc("POST /api/v1/instance/{action}", a.instanceAction)
	mux.HandleFunc("POST /api/v1/image/{action}", a.imageMaintenance)
	mux.HandleFunc("POST /api/v1/images/check", a.checkImages)
	mux.HandleFunc("POST /api/v1/images/automatic", a.setImageAutomatic)
	mux.HandleFunc("GET /api/v1/storage", a.storage)
	mux.HandleFunc("POST /api/v1/storage/clean-images", a.cleanImages)
	mux.HandleFunc("POST /api/v1/host/{action}", a.hostMaintenance)
	mux.HandleFunc("GET /api/v1/host/unattended-upgrades", a.hostUnattended)
	mux.HandleFunc("POST /api/v1/host/unattended-upgrades", a.hostUnattended)
	mux.HandleFunc("POST /api/v1/host/eeprom/{action}", a.eepromMaintenance)
	mux.HandleFunc("GET /api/v1/host/hardware", a.hostHardware)
	mux.HandleFunc("GET /api/v1/host/battery", a.hostBattery)
	mux.HandleFunc("GET /api/v1/containers/{id}/info", a.containerDetails)
	mux.HandleFunc("POST /api/v1/containers/{id}/environment/reveal", a.containerEnvironmentValue)
	mux.HandleFunc("POST /api/v1/host/power", a.hostPower)
	mux.HandleFunc("GET /api/v1/host/reboot-schedule", a.hostRebootSchedule)
	mux.HandleFunc("POST /api/v1/host/reboot-schedule", a.hostRebootSchedule)
	mux.HandleFunc("POST /api/v1/host/reboot-schedule/preview", a.hostRebootSchedulePreview)
	mux.HandleFunc("POST /api/v1/host/hostname", a.hostHostnameConfigure)
	mux.HandleFunc("GET /api/v1/host/time", a.hostTime)
	mux.HandleFunc("POST /api/v1/host/time/setup", a.hostTimeSetup)
	mux.HandleFunc("POST /api/v1/host/time", a.hostTimeConfigure)
	mux.HandleFunc("POST /api/v1/host/time/sync", a.hostTimeSync)
	mux.HandleFunc("GET /api/v1/services/catalog", a.serviceCatalog)
	mux.HandleFunc("POST /api/v1/services/{service}/{action}", a.serviceAction)
	mux.HandleFunc("GET /api/v1/services/{service}/logs", a.serviceLogs)
	mux.HandleFunc("POST /api/v1/docker-services/{action}", a.externalAction)
	mux.HandleFunc("GET /api/v1/docker-services/{id}/logs", a.externalLogs)
	mux.HandleFunc("POST /api/v1/update/check", a.checkUpdate)
	mux.HandleFunc("POST /api/v1/update/automatic", a.setAutomaticUpdate)
	mux.HandleFunc("POST /api/v1/update", a.startUpdate)
	mux.HandleFunc("GET /api/", func(w http.ResponseWriter, r *http.Request) { fail(w, 404, "Route inconnue") })
	static, _ := fs.Sub(assets, "static")
	files := http.FileServer(http.FS(static))
	mux.Handle("GET /", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !staticPath(r.URL.Path) {
			http.NotFound(w, r)
			return
		}
		if r.URL.Path == "/" {
			nonce, err := auth.Random()
			if err != nil {
				fail(w, 500, "Interface indisponible")
				return
			}
			page, err := fs.ReadFile(static, "index.html")
			if err != nil {
				fail(w, 500, "Interface indisponible")
				return
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self' 'nonce-"+nonce+"'; connect-src 'self'; img-src 'self' data:; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
			_, _ = io.WriteString(w, strings.ReplaceAll(string(page), "{{JEEHOST_CSP_NONCE}}", nonce))
			return
		}
		files.ServeHTTP(w, r)
	}))
	return a.guard(mux), nil
}

func reply(w http.ResponseWriter, code int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(value)
}
func fail(w http.ResponseWriter, code int, message string) {
	body := map[string]string{"error": message}
	// Only an explicit operation-lock refusal is safe to resubmit. Other
	// conflicts may require new input or follow a partially completed action.
	if code == http.StatusConflict && message == lock.ErrBusy.Error() {
		body["code"] = "operation_busy"
	}
	reply(w, code, body)
}

func (a *API) allowedHost(value string) bool {
	configured := ""
	if a.options.Snapshot != nil {
		configured = a.options.Snapshot().Config.TLS.Hostname
	}
	return AllowedHost(value, a.hostname, configured)
}

// AllowedHost keeps the plaintext redirect and the HTTPS guard on the same
// local-name policy, including hostname changes made since service startup.
func AllowedHost(value, startupHostname, configuredHostname string) bool {
	h := value
	if name, _, err := net.SplitHostPort(value); err == nil {
		h = name
	}
	h = strings.ToLower(strings.Trim(h, "[]"))
	// Accept the new hostname immediately, while keeping the startup name
	// usable for an existing browser session until Jeehost is restarted.
	current, _ := os.Hostname()
	match := func(name string) bool {
		short, _, _ := strings.Cut(name, ".")
		return name != "" && (h == name || h == name+".local" || h == short || h == short+".local")
	}
	if configuredHostname != "" && strings.EqualFold(h, configuredHostname) {
		return true
	}
	return net.ParseIP(h) != nil || h == "localhost" || match(startupHostname) || match(strings.ToLower(current))
}

// All web operations, downloads and console upgrades share this session boundary.
// Origin + per-process token protect writes; Host validation limits DNS rebinding.
func (a *API) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self'; connect-src 'self'; img-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		if !a.allowedHost(r.Host) {
			fail(w, 403, "Utilisez l'adresse IP de la machine ou son nom local.")
			return
		}
		if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" && site != "none" {
			// A click from another origin may open the public entry document only.
			if r.Method != http.MethodGet || r.URL.Path != "/" ||
				r.Header.Get("Sec-Fetch-Mode") != "navigate" ||
				r.Header.Get("Sec-Fetch-Dest") != "document" ||
				r.Header.Get("Sec-Fetch-User") != "?1" {
				fail(w, 403, "Requête provenant d'un autre site refusée")
				return
			}
		}
		if origin := r.Header.Get("Origin"); origin != "" {
			u, err := url.Parse(origin)
			scheme := "http"
			if r.TLS != nil {
				scheme = "https"
			}
			if err != nil || u.Scheme != scheme || u.Host != r.Host || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || u.User != nil {
				fail(w, 403, "Origine refusée")
				return
			}
		}
		var ok bool
		r, ok = a.authenticateRequest(w, r)
		if !ok {
			return
		}
		if r.Method != "GET" && r.Method != "HEAD" && r.URL.Path != "/api/v1/auth/login" && !recoveryPublicPath(r.URL.Path) && !(trustedLocal(r) && r.URL.Path == "/api/v1/auth/recovery/button") {
			if !sameCSRF(r) {
				fail(w, 403, "Jeton de protection absent ou expiré ; rechargez la page")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func (a *API) status(w http.ResponseWriter, r *http.Request) {
	if a.options.ViewActivity != nil && !trustedLocal(r) {
		a.options.ViewActivity()
	}
	s := a.options.Snapshot()
	if a.options.EEPROM != nil {
		s.EEPROM = a.options.EEPROM.Report()
	}
	s.Power, _ = a.options.Tasks.PendingPower()
	items, err := a.options.Tasks.List()
	s.Tasks = items
	s.TasksTruncated = err != nil || len(items) > 100
	if err != nil {
		s.Warnings = append(append([]string{}, s.Warnings...), err.Error())
		s.Observation = true
	}
	if len(s.Tasks) > 100 {
		s.Tasks = s.Tasks[:100]
	}
	if a.options.Updates != nil {
		s.SelfUpdate = a.options.Updates.Status()
	}
	if a.options.Reboot != nil {
		editable := s.Host.Systemd && !s.Observation && !s.SelfUpdate.WorkerActive()
		status, err := a.options.Reboot.Summary()
		if err != nil {
			s.RebootSchedule = &rebootScheduleReport{Error: err.Error()}
		} else {
			s.RebootSchedule = &rebootScheduleReport{RebootScheduleStatus: &status, Editable: editable}
		}
	}
	if a.options.Installation != nil {
		s.Installation.SupervisionError = a.options.Installation.SupervisionError()
		images := a.options.Installation.ImageUpdatesStatus()
		s.ContainerImages = &images
		s.ImageUpdate = a.options.Installation.LatestImageStatus(s.Installation.State, images)
		s.HostUpdate = a.options.Installation.HostStatus()
	}
	if a.options.Network != nil {
		pending, e := a.options.Network.PendingStatus()
		s.Network.Pending = pending
		s.Network.Scans = a.options.Network.Scans()
		s.Network.Priority = a.options.Network.PriorityStatus()
		if e != nil {
			s.Network.Error = e.Error()
		}
	}
	if a.options.Cellular != nil {
		r := a.options.Cellular.Status()
		s.Cellular = &r
	}
	s.LogSources = a.options.Logs.Sources(s.Services, s.DockerServices)
	reply(w, 200, s)
}

func readBody(w http.ResponseWriter, r *http.Request, value any) bool {
	return readBodyLimit(w, r, value, 2048)
}
func readBodyLimit(w http.ResponseWriter, r *http.Request, value any, limit int64) bool {
	if r.Header.Get("Content-Type") != "application/json" {
		fail(w, 415, "Content-Type application/json requis")
		return false
	}
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
	d.DisallowUnknownFields()
	if d.Decode(value) != nil || !errors.Is(d.Decode(new(any)), io.EOF) {
		fail(w, 400, "Corps JSON invalide")
		return false
	}
	return true
}

func (a *API) updateAllowed(w http.ResponseWriter) bool {
	if a.options.Updates == nil {
		fail(w, 409, "Mise à jour web indisponible sur cette installation")
		return false
	}
	if a.options.Snapshot().Observation {
		fail(w, 409, "Observation seule : corrigez la configuration ou l'état avant une opération")
		return false
	}
	items, err := a.options.Tasks.List()
	if err != nil {
		fail(w, 409, err.Error())
		return false
	}
	for _, t := range items {
		if t.Status == "running" {
			fail(w, 409, lock.ErrBusy.Error())
			return false
		}
	}
	return true
}

func (a *API) checkUpdate(w http.ResponseWriter, r *http.Request) {
	if !a.updateAllowed(w) {
		return
	}
	var body struct {
		Channel update.Channel `json:"channel"`
	}
	if !readBody(w, r, &body) {
		return
	}
	if err := body.Channel.Validate(); err != nil {
		fail(w, 400, err.Error())
		return
	}
	if err := a.options.Updates.Check(a.options.Context, body.Channel); err != nil {
		fail(w, 409, err.Error())
		return
	}
	reply(w, 202, map[string]string{"status": "checking"})
}

func (a *API) setAutomaticUpdate(w http.ResponseWriter, r *http.Request) {
	if !a.updateAllowed(w) {
		return
	}
	var body struct {
		Enabled *bool `json:"enabled"`
	}
	if !readBody(w, r, &body) {
		return
	}
	if body.Enabled == nil {
		fail(w, 400, "enabled doit être un booléen")
		return
	}
	if err := a.options.Updates.SetAutomatic(*body.Enabled); err != nil {
		fail(w, 409, err.Error())
		return
	}
	reply(w, 200, map[string]bool{"enabled": *body.Enabled})
}

func (a *API) startUpdate(w http.ResponseWriter, r *http.Request) {
	if !a.updateAllowed(w) {
		return
	}
	var body struct {
		Version string         `json:"version"`
		Channel update.Channel `json:"channel"`
	}
	if !readBody(w, r, &body) {
		return
	}
	if err := body.Channel.Validate(); err != nil {
		fail(w, 400, err.Error())
		return
	}
	// Starting the independent unit outlives a browser disconnection, but is bounded.
	ctx, cancel := context.WithTimeout(a.options.Context, 6*time.Second)
	defer cancel()
	request, err := a.options.Updates.Start(ctx, body.Version, body.Channel)
	if err != nil {
		fail(w, 409, err.Error())
		return
	}
	w.Header().Set("Location", "/api/v1/status")
	reply(w, 202, request)
}

func (a *API) installDocker(w http.ResponseWriter, r *http.Request) {
	if !a.installationAllowed(w) {
		return
	}
	var body struct{}
	if !readBody(w, r, &body) {
		return
	}
	a.startTask(w, "docker-install", a.options.Installation.InstallDockerWork())
}

func (a *API) installFull(w http.ResponseWriter, r *http.Request) {
	if !a.installationAllowed(w) {
		return
	}
	var body struct {
		Version string `json:"version"`
	}
	if !readBody(w, r, &body) {
		return
	}
	a.startTask(w, "install-full", a.options.Installation.InstallVersionWork(body.Version))
}

func (a *API) installationAllowed(w http.ResponseWriter) bool {
	if a.options.Installation == nil {
		fail(w, 409, "Installation complète indisponible")
		return false
	}
	snapshot := a.options.Snapshot()
	if snapshot.Observation || !snapshot.Installation.Enabled {
		fail(w, 409, "Installation indisponible : "+snapshot.Installation.Reason)
		return false
	}
	// A detached updater may be starting before it obtains the shared task lock.
	if a.options.Updates != nil {
		u := a.options.Updates.Status()
		if u.WorkerActive() {
			fail(w, 409, lock.ErrBusy.Error())
			return false
		}
	}
	return true
}

func (a *API) instanceAction(w http.ResponseWriter, r *http.Request) {
	if !a.installationAllowed(w) {
		return
	}
	var body struct {
		Mode string `json:"mode"`
	}
	if !readBody(w, r, &body) {
		return
	}
	action := r.PathValue("action")
	if err := deploy.ValidateAction(action, body.Mode); err != nil {
		fail(w, 400, err.Error())
		return
	}
	a.startTask(w, "jeedom-"+action, a.options.Installation.ActionWork(action, body.Mode))
}

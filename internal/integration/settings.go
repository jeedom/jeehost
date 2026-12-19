package integration

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"os"
	"time"

	"github.com/jeedom/jeehost/internal/cellular"
	"github.com/jeedom/jeehost/internal/deploy"
	"github.com/jeedom/jeehost/internal/host"
	"github.com/jeedom/jeehost/internal/lock"
	"github.com/jeedom/jeehost/internal/network"
	"github.com/jeedom/jeehost/internal/provision"
	"github.com/jeedom/jeehost/internal/tasks"
)

type SettingsOptions struct {
	Host          *host.Controller
	Reboot        *host.RebootScheduler
	Network       *network.Manager
	Cellular      *cellular.Manager
	InstallChrony func(context.Context, func(string) error) error
	WriteAllowed  func() error
	WebAddress    string
}

func (a *API) settingsRoutes(route func(string, map[string]http.HandlerFunc)) {
	route("/host/hostname", map[string]http.HandlerFunc{"GET": a.hostHostname, "POST": a.hostHostnameConfigure})
	route("/host/time", map[string]http.HandlerFunc{"GET": a.hostTime, "POST": a.hostTimeConfigure})
	route("/host/time/setup", map[string]http.HandlerFunc{"POST": a.hostTimeSetup})
	route("/host/time/sync", map[string]http.HandlerFunc{"POST": a.hostTimeSync})
	route("/host/reboot-schedule", map[string]http.HandlerFunc{"GET": a.hostRebootSchedule, "POST": a.hostRebootScheduleConfigure})
	route("/host/unattended-upgrades", map[string]http.HandlerFunc{"GET": a.hostUnattended, "POST": a.hostUnattended})
	route("/network/status", map[string]http.HandlerFunc{"GET": a.networkStatus})
	route("/network/internet-check", map[string]http.HandlerFunc{"POST": a.networkInternetCheck})
	route("/network/pending", map[string]http.HandlerFunc{"GET": a.networkPending})
	route("/network/apply", map[string]http.HandlerFunc{"POST": a.networkApply})
	route("/network/confirm", map[string]http.HandlerFunc{"POST": a.networkConfirm})
	route("/network/cancel", map[string]http.HandlerFunc{"POST": a.networkCancel})
	route("/network/setup", map[string]http.HandlerFunc{"POST": a.networkSetup})
	route("/network/setup/cancel", map[string]http.HandlerFunc{"POST": a.networkSetupCancel})
	route("/wifi/scan", map[string]http.HandlerFunc{"POST": a.wifiScan})
	route("/hotspot/install", map[string]http.HandlerFunc{"POST": a.hotspotInstall})
	route("/cellular/status", map[string]http.HandlerFunc{"GET": a.cellularStatus})
	route("/cellular/{action}", map[string]http.HandlerFunc{"POST": a.cellularAction})
}

func (a *API) settingsWriteBlock() (code, message string) {
	if a.options.Snapshot().Observation {
		return "observation_only", "Jeehost est en observation seule"
	}
	if check := a.options.Settings.WriteAllowed; check != nil {
		if err := check(); err != nil {
			return "operation_unavailable", err.Error()
		}
	}
	return "", ""
}

func (a *API) settingsWritable(w http.ResponseWriter) bool {
	if code, message := a.settingsWriteBlock(); code != "" {
		fail(w, 409, code, message)
		return false
	}
	return true
}

func available(w http.ResponseWriter, enabled bool, message string) bool {
	if !enabled {
		fail(w, 503, "settings_unavailable", message)
	}
	return enabled
}

func (a *API) hostAvailable(w http.ResponseWriter) bool {
	return available(w, a.options.Settings.Host != nil, "Gestion de l’hôte indisponible")
}

func (a *API) hostHostname(w http.ResponseWriter, r *http.Request) {
	if !a.hostAvailable(w) {
		return
	}
	name, err := os.Hostname()
	if err != nil {
		fail(w, 503, "settings_unavailable", "Nom d’hôte indisponible")
		return
	}
	reply(w, 200, host.HostnameRequest{Hostname: name})
}

func (a *API) hostHostnameConfigure(w http.ResponseWriter, r *http.Request) {
	if !a.hostAvailable(w) || !a.settingsWritable(w) {
		return
	}
	var request host.HostnameRequest
	if !body(w, r, &request) {
		return
	}
	if err := request.Validate(); err != nil {
		fail(w, 400, "invalid_request", err.Error())
		return
	}
	a.startTask(w, "host-hostname-configure", a.options.Settings.Host.ConfigureHostnameWork(request))
}

func (a *API) hostTime(w http.ResponseWriter, r *http.Request) {
	if !a.hostAvailable(w) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 6*time.Second)
	defer cancel()
	controller := a.options.Settings.Host
	report := controller.TimeStatus(ctx)
	if r.URL.Query().Get("zones") == "1" {
		zones, err := controller.Timezones(ctx)
		if err != nil {
			fail(w, 503, "settings_unavailable", err.Error())
			return
		}
		report.Timezones = zones
	}
	reply(w, 200, report)
}

func (a *API) hostTimeConfigure(w http.ResponseWriter, r *http.Request) {
	if !a.hostAvailable(w) || !a.settingsWritable(w) {
		return
	}
	var request host.TimeRequest
	if !body(w, r, &request) {
		return
	}
	if err := request.Validate(); err != nil {
		fail(w, 400, "invalid_request", err.Error())
		return
	}
	a.startTask(w, "host-time-configure", a.options.Settings.Host.ConfigureTimeWork(request))
}

func (a *API) hostTimeSetup(w http.ResponseWriter, r *http.Request) {
	if !a.hostAvailable(w) || !a.settingsWritable(w) ||
		!available(w, a.options.Settings.InstallChrony != nil, "Installation de Chrony indisponible") ||
		!body(w, r, &struct{}{}) {
		return
	}
	a.startTask(w, "host-time-setup", a.options.Settings.Host.SetupTimeWork(a.options.Settings.InstallChrony))
}

func (a *API) hostTimeSync(w http.ResponseWriter, r *http.Request) {
	if !a.hostAvailable(w) || !a.settingsWritable(w) || !body(w, r, &struct{}{}) {
		return
	}
	a.startTask(w, "host-time-sync", a.options.Settings.Host.SyncTimeWork())
}

func (a *API) hostRebootSchedule(w http.ResponseWriter, _ *http.Request) {
	scheduler := a.options.Settings.Reboot
	if !available(w, scheduler != nil, "Planification du redémarrage indisponible") {
		return
	}
	status, err := scheduler.Status(nil)
	if err != nil {
		fail(w, 503, "settings_unavailable", err.Error())
		return
	}
	code, _ := a.settingsWriteBlock()
	reply(w, 200, struct {
		host.RebootScheduleStatus
		Editable bool `json:"editable"`
	}{status, code == "" && a.options.Snapshot().Host.Systemd})
}

func (a *API) hostRebootScheduleConfigure(w http.ResponseWriter, r *http.Request) {
	scheduler := a.options.Settings.Reboot
	if !available(w, scheduler != nil, "Planification du redémarrage indisponible") || !a.settingsWritable(w) {
		return
	}
	var request struct {
		host.RebootSchedule
		Enabled *bool `json:"enabled"`
	}
	if !body(w, r, &request) {
		return
	}
	if request.Enabled == nil {
		fail(w, 400, "invalid_request", "État d’activation de la planification requis")
		return
	}
	settings := request.RebootSchedule
	settings.Enabled = *request.Enabled
	if err := settings.Validate(); err != nil {
		fail(w, 400, "invalid_request", err.Error())
		return
	}
	if err := scheduler.Save(a.options.Context, settings); err != nil {
		if errors.Is(err, lock.ErrBusy) {
			fail(w, 409, "busy", err.Error())
		} else {
			fail(w, 409, "operation_unavailable", err.Error())
		}
		return
	}
	a.hostRebootSchedule(w, r)
}

func (a *API) hostUnattended(w http.ResponseWriter, r *http.Request) {
	installation := a.options.Installation
	if !available(w, installation != nil, "Maintenance système indisponible") {
		return
	}
	snapshot := a.options.Snapshot()
	code, message := a.settingsWriteBlock()
	if code == "" && (!snapshot.Jeedom.Enabled || !snapshot.Host.Systemd) {
		code, message = "operation_unavailable", "Configuration des mises à jour automatiques indisponible"
	}
	if r.Method == http.MethodGet {
		status, err := installation.HostMaintainer().UnattendedStatus(r.Context())
		if err != nil {
			fail(w, 503, "settings_unavailable", err.Error())
			return
		}
		status.RebootRequired = status.RebootRequired || snapshot.Host.RebootRequired
		reply(w, 200, struct {
			provision.UnattendedStatus
			Editable          bool `json:"editable"`
			FrequencyEditable bool `json:"frequency_editable"`
		}{status, code == "", code == ""})
		return
	}
	if code != "" {
		fail(w, 409, code, message)
		return
	}
	var request deploy.HostUnattendedRequest
	if !body(w, r, &request) {
		return
	}
	work, err := installation.HostUnattendedWork(request, snapshot.Host.MachineType, a.options.Settings.Network)
	if err != nil {
		fail(w, 400, "invalid_request", err.Error())
		return
	}
	a.startTask(w, deploy.HostUnattendedTask, work)
}

func (a *API) networkAvailable(w http.ResponseWriter) bool {
	return available(w, a.options.Settings.Network != nil, "Gestion réseau indisponible")
}

func (a *API) networkStatus(w http.ResponseWriter, r *http.Request) {
	if !a.networkAvailable(w) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 6*time.Second)
	defer cancel()
	reply(w, 200, a.options.Settings.Network.Inspect(ctx))
}

func (a *API) networkInternetCheck(w http.ResponseWriter, r *http.Request) {
	if !a.networkAvailable(w) || !a.settingsWritable(w) {
		return
	}
	var settings network.InternetCheckSettings
	if !body(w, r, &settings) {
		return
	}
	if err := settings.Validate(); err != nil {
		fail(w, 400, "invalid_request", err.Error())
		return
	}
	a.startTask(w, network.InternetCheckTask, a.options.Settings.Network.InternetCheckWork(*settings.Enabled))
}

func (a *API) networkPending(w http.ResponseWriter, r *http.Request) {
	if !a.networkAvailable(w) {
		return
	}
	pending, err := a.options.Settings.Network.PendingStatus()
	if err != nil {
		fail(w, 409, "operation_unavailable", err.Error())
		return
	}
	reply(w, 200, map[string]*network.Change{"pending": pending})
}

func (a *API) networkListenerAllowed(w http.ResponseWriter) bool {
	address := a.options.Settings.WebAddress
	if address != "0.0.0.0" && address != "::" {
		fail(w, 409, "operation_unavailable", "L’interface Jeehost doit écouter sur 0.0.0.0 ou :: avant un changement d’adresse réseau")
		return false
	}
	return true
}

func (a *API) networkApply(w http.ResponseWriter, r *http.Request) {
	if !a.networkAvailable(w) || !a.settingsWritable(w) || !a.networkListenerAllowed(w) {
		return
	}
	var request network.Request
	if !bodyLimit(w, r, &request, network.ApplyBodyLimit) {
		return
	}
	if err := request.Validate(); err != nil {
		fail(w, 400, "invalid_request", err.Error())
		return
	}
	manager := a.options.Settings.Network
	if err := manager.CheckTarget(request); err != nil {
		fail(w, 409, "operation_unavailable", err.Error())
		return
	}
	a.startTask(w, "network-change", manager.Work(request))
}

// The machine listener is on loopback. The authenticated caller supplies its
// own incoming socket's local address, never Host or a forwarded header.
func (a *API) networkConfirm(w http.ResponseWriter, r *http.Request) {
	if !a.networkAvailable(w) {
		return
	}
	var request struct {
		ID      string `json:"id"`
		LocalIP string `json:"local_ip"`
	}
	if !body(w, r, &request) {
		return
	}
	ip, err := netip.ParseAddr(request.LocalIP)
	if err != nil || ip.Zone() != "" || !ip.Unmap().IsGlobalUnicast() {
		fail(w, 400, "invalid_request", "Adresse IP locale de la connexion Jeedom requise")
		return
	}
	if !assignedLocalIP(ip.Unmap()) {
		fail(w, 409, "operation_conflict", "Confirmez depuis une adresse active de cette machine")
		return
	}
	if err := a.options.Settings.Network.Confirm(request.ID, ip.Unmap().String(), false); err != nil {
		fail(w, 409, "operation_conflict", err.Error())
		return
	}
	reply(w, 200, map[string]string{"status": "confirmed"})
}

func assignedLocalIP(ip netip.Addr) bool {
	addresses, err := net.InterfaceAddrs()
	if err != nil {
		return false
	}
	for _, address := range addresses {
		prefix, err := netip.ParsePrefix(address.String())
		if err == nil && prefix.Addr().Unmap() == ip {
			return true
		}
	}
	return false
}

func (a *API) networkCancel(w http.ResponseWriter, r *http.Request) {
	if !a.networkAvailable(w) {
		return
	}
	var request struct {
		ID string `json:"id"`
	}
	if !body(w, r, &request) {
		return
	}
	if err := a.options.Settings.Network.Cancel(request.ID); err != nil {
		fail(w, 409, "operation_conflict", err.Error())
		return
	}
	reply(w, 202, map[string]string{"status": "rollback"})
}

func (a *API) networkSetup(w http.ResponseWriter, r *http.Request) {
	if !a.networkAvailable(w) || !a.settingsWritable(w) || !a.networkListenerAllowed(w) || !body(w, r, &struct{}{}) {
		return
	}
	a.startTask(w, "network-manager-install", a.options.Settings.Network.InstallNetworkManagerWork())
}

func (a *API) networkSetupCancel(w http.ResponseWriter, r *http.Request) {
	if !a.networkAvailable(w) || !body(w, r, &struct{}{}) {
		return
	}
	a.startTask(w, "network-manager-cancel", a.options.Settings.Network.CancelNetworkManagerWork())
}

func (a *API) wifiScan(w http.ResponseWriter, r *http.Request) {
	if !a.networkAvailable(w) || !a.settingsWritable(w) {
		return
	}
	var request struct {
		Interface string `json:"interface"`
	}
	if !body(w, r, &request) {
		return
	}
	manager := a.options.Settings.Network
	if err := manager.CheckTarget(network.Request{Interface: request.Interface, Action: "scan"}); err != nil {
		fail(w, 409, "operation_unavailable", err.Error())
		return
	}
	a.startTask(w, "network-scan", manager.ScanWork(request.Interface))
}

func (a *API) hotspotInstall(w http.ResponseWriter, r *http.Request) {
	if !a.networkAvailable(w) || !a.settingsWritable(w) || !body(w, r, &struct{}{}) {
		return
	}
	a.startTask(w, "network-hotspot-install", a.options.Settings.Network.InstallHotspotWork())
}

func (a *API) cellularAvailable(w http.ResponseWriter) bool {
	return available(w, a.options.Settings.Cellular != nil, "Gestion 4G indisponible")
}

func (a *API) cellularStatus(w http.ResponseWriter, r *http.Request) {
	if !a.cellularAvailable(w) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 6*time.Second)
	defer cancel()
	reply(w, 200, a.options.Settings.Cellular.Refresh(ctx))
}

func (a *API) cellularAction(w http.ResponseWriter, r *http.Request) {
	if !a.cellularAvailable(w) || !a.networkAvailable(w) || !a.settingsWritable(w) {
		return
	}
	settings := a.options.Settings
	if pending, err := settings.Network.PendingStatus(); err != nil || pending != nil {
		fail(w, 409, "operation_conflict", "Terminez le changement réseau en cours avant de configurer la 4G")
		return
	}
	action := r.PathValue("action")
	var work tasks.Work
	if action == "configure" {
		var request cellular.Request
		if !body(w, r, &request) {
			return
		}
		if err := request.Validate(); err != nil {
			fail(w, 400, "invalid_request", err.Error())
			return
		}
		work = settings.Cellular.ConfigureWork(request)
	} else {
		if !body(w, r, &struct{}{}) {
			return
		}
		switch action {
		case "install":
			work = settings.Cellular.InstallWork()
		case "disable":
			work = settings.Cellular.DisableWork()
		case "power":
			work = settings.Cellular.PowerWork()
		default:
			fail(w, 404, "not_found", "Action 4G inconnue")
			return
		}
	}
	if action == "install" || action == "configure" {
		ctx, cancel := context.WithTimeout(r.Context(), 6*time.Second)
		defer cancel()
		if err := settings.Network.RequireSetup(ctx); err != nil {
			fail(w, 409, "operation_unavailable", err.Error())
			return
		}
	}
	a.startTask(w, "cellular-"+action, work)
}

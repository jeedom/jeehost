package web

import (
	"context"
	"net/http"
	"time"

	"github.com/jeedom/jeehost/internal/host"
)

func (a *API) hostHardware(w http.ResponseWriter, r *http.Request) {
	if !a.hostAllowed(w, false) {
		return
	}
	reply(w, http.StatusOK, a.options.Host.Hardware())
}

func (a *API) hostBattery(w http.ResponseWriter, r *http.Request) {
	if !a.hostAllowed(w, false) {
		return
	}
	details, ok := a.options.Host.Battery()
	if !ok {
		fail(w, http.StatusNotFound, "informations batterie réservées à la Luna")
		return
	}
	reply(w, http.StatusOK, details)
}

func (a *API) hostAllowed(w http.ResponseWriter, mutate bool) bool {
	if a.options.Host == nil {
		fail(w, 409, "gestion de l’hôte indisponible")
		return false
	}
	if mutate {
		if message := a.hostMutationBlock(); message != "" {
			fail(w, http.StatusConflict, message)
			return false
		}
	}
	return true
}

func (a *API) hostMutationBlock() string {
	if a.options.Snapshot().Observation {
		return "Observation seule : corrigez la configuration avant une opération hôte"
	}
	if a.options.Updates != nil && a.options.Updates.Status().WorkerActive() {
		return "Mise à jour Jeehost en cours"
	}
	return ""
}
func (a *API) hostPower(w http.ResponseWriter, r *http.Request) {
	if !a.hostAllowed(w, true) {
		return
	}
	var body struct {
		Action  string `json:"action"`
		Confirm bool   `json:"confirm"`
	}
	if !readBody(w, r, &body) {
		return
	}
	if body.Action != "reboot" && body.Action != "poweroff" {
		fail(w, 400, "action hôte inconnue")
		return
	}
	if !body.Confirm {
		fail(w, 400, "confirmation de l’interruption de la machine et de ses services requise")
		return
	}
	a.startTask(w, "host-"+body.Action, a.options.Tasks.PowerWork(body.Action, a.options.Host.Power))
}

func (a *API) rebootScheduler(w http.ResponseWriter, mutate bool) *host.RebootScheduler {
	scheduler := a.options.Reboot
	if !a.hostAllowed(w, mutate) {
		return nil
	}
	if scheduler == nil {
		fail(w, http.StatusConflict, "planification du redémarrage indisponible")
	}
	return scheduler
}

func (a *API) readRebootSchedule(w http.ResponseWriter, r *http.Request, settings *host.RebootSchedule) bool {
	if !readBody(w, r, settings) {
		return false
	}
	if err := settings.Validate(); err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return false
	}
	return true
}

func (a *API) hostRebootSchedule(w http.ResponseWriter, r *http.Request) {
	write := r.Method == http.MethodPost
	scheduler := a.rebootScheduler(w, write)
	if scheduler == nil {
		return
	}
	if write {
		var settings host.RebootSchedule
		if !a.readRebootSchedule(w, r, &settings) {
			return
		}
		if err := scheduler.Save(a.options.Context, settings); err != nil {
			fail(w, http.StatusConflict, err.Error())
			return
		}
	}
	a.replyRebootSchedule(w, scheduler, nil)
}

func (a *API) hostRebootSchedulePreview(w http.ResponseWriter, r *http.Request) {
	scheduler := a.rebootScheduler(w, false)
	if scheduler == nil {
		return
	}
	var settings host.RebootSchedule
	if a.readRebootSchedule(w, r, &settings) {
		a.replyRebootSchedule(w, scheduler, &settings)
	}
}

func (a *API) replyRebootSchedule(w http.ResponseWriter, scheduler *host.RebootScheduler, settings *host.RebootSchedule) {
	status, err := scheduler.Status(settings)
	if err != nil {
		fail(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	reply(w, http.StatusOK, rebootScheduleReport{
		RebootScheduleStatus: &status,
		Editable:             a.hostMutationBlock() == "" && a.options.Snapshot().Host.Systemd,
	})
}

type rebootScheduleReport struct {
	*host.RebootScheduleStatus
	Editable bool   `json:"editable"`
	Error    string `json:"error,omitempty"`
}

func (a *API) hostHostnameConfigure(w http.ResponseWriter, r *http.Request) {
	if !a.hostAllowed(w, true) {
		return
	}
	var body host.HostnameRequest
	if !readBody(w, r, &body) {
		return
	}
	if err := body.Validate(); err != nil {
		fail(w, 400, err.Error())
		return
	}
	a.startTask(w, "host-hostname-configure", a.options.Host.ConfigureHostnameWork(body))
}
func (a *API) hostTime(w http.ResponseWriter, r *http.Request) {
	if !a.hostAllowed(w, false) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 6*time.Second)
	defer cancel()
	report := a.options.Host.TimeStatus(ctx)
	if r.URL.Query().Get("zones") == "1" {
		zones, err := a.options.Host.Timezones(ctx)
		if err != nil {
			fail(w, 503, err.Error())
			return
		}
		report.Timezones = zones
	}
	reply(w, 200, report)
}
func (a *API) hostTimeSetup(w http.ResponseWriter, r *http.Request) {
	if !a.hostAllowed(w, true) {
		return
	}
	var body struct{}
	if !readBody(w, r, &body) {
		return
	}
	a.startTask(w, "host-time-setup", a.options.Host.SetupTimeWork(a.options.InstallChrony))
}

func (a *API) hostTimeConfigure(w http.ResponseWriter, r *http.Request) {
	if !a.hostAllowed(w, true) {
		return
	}
	var body host.TimeRequest
	if !readBody(w, r, &body) {
		return
	}
	if err := body.Validate(); err != nil {
		fail(w, 400, err.Error())
		return
	}
	a.startTask(w, "host-time-configure", a.options.Host.ConfigureTimeWork(body))
}
func (a *API) hostTimeSync(w http.ResponseWriter, r *http.Request) {
	if !a.hostAllowed(w, true) {
		return
	}
	var body struct{}
	if !readBody(w, r, &body) {
		return
	}
	a.startTask(w, "host-time-sync", a.options.Host.SyncTimeWork())
}

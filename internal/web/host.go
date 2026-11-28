package web

import (
	"context"
	"net/http"
	"time"

	"github.com/jeedom/jeego/internal/host"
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
	if !mutate {
		return true
	}
	if a.options.Snapshot().Observation {
		fail(w, 409, "Observation seule : corrigez la configuration avant une opération hôte")
		return false
	}
	if a.options.Updates != nil {
		u := a.options.Updates.Status()
		if u.WorkerActive() {
			fail(w, 409, "Mise à jour Jeego en cours")
			return false
		}
	}
	return true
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

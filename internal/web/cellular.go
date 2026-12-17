package web

import (
	"context"
	"net/http"
	"time"

	"github.com/jeedom/jeehost/internal/cellular"
	"github.com/jeedom/jeehost/internal/tasks"
)

func (a *API) cellularStatus(w http.ResponseWriter, r *http.Request) {
	if a.options.Cellular == nil {
		fail(w, 409, "Gestion 4G indisponible")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 6*time.Second)
	defer cancel()
	reply(w, 200, a.options.Cellular.Refresh(ctx))
}
func (a *API) cellularAction(w http.ResponseWriter, r *http.Request) {
	if a.options.Cellular == nil {
		fail(w, 409, "Gestion 4G indisponible")
		return
	}
	if !a.networkAvailable(w, true) {
		return
	}
	if a.options.Updates != nil {
		u := a.options.Updates.Status()
		if u.WorkerActive() {
			fail(w, 409, "Mise à jour Jeehost en cours")
			return
		}
	}
	if p, err := a.options.Network.PendingStatus(); err != nil || p != nil {
		fail(w, 409, "Terminez le changement réseau en cours avant de configurer la 4G")
		return
	}
	var work tasks.Work
	action := r.PathValue("action")
	if action == "configure" {
		var body cellular.Request
		if !readBody(w, r, &body) {
			return
		}
		if err := body.Validate(); err != nil {
			fail(w, 400, err.Error())
			return
		}
		work = a.options.Cellular.ConfigureWork(body)
	} else {
		var empty struct{}
		if !readBody(w, r, &empty) {
			return
		}
		switch action {
		case "install":
			work = a.options.Cellular.InstallWork()
		case "disable":
			work = a.options.Cellular.DisableWork()
		case "power":
			work = a.options.Cellular.PowerWork()
		default:
			fail(w, 404, "Action 4G inconnue")
			return
		}
	}
	if action := r.PathValue("action"); action == "install" || action == "configure" {
		// Same bound as the machine API: NetworkManager may be slow to answer.
		ctx, cancel := context.WithTimeout(r.Context(), 6*time.Second)
		defer cancel()
		if err := a.options.Network.RequireSetup(ctx); err != nil {
			fail(w, 409, err.Error())
			return
		}
	}
	a.startTask(w, "cellular-"+action, work)
}

package web

import (
	"github.com/jeedom/jeego/internal/tasks"
	"net/http"
)

func (a *API) imageMaintenance(w http.ResponseWriter, r *http.Request) { a.maintenance(w, r, "image") }
func (a *API) hostMaintenance(w http.ResponseWriter, r *http.Request)  { a.maintenance(w, r, "host") }
func (a *API) maintenance(w http.ResponseWriter, r *http.Request, scope string) {
	if !a.installationAllowed(w) {
		return
	}
	action := r.PathValue("action")
	if action != "check" && action != "update" {
		fail(w, 400, "action de maintenance inconnue")
		return
	}
	var body struct {
		Confirm bool `json:"confirm"`
		Force   bool `json:"force"`
	}
	if !readBody(w, r, &body) {
		return
	}
	if body.Force && (scope != "image" || action != "update") {
		fail(w, 400, "recréation forcée réservée à la mise à jour d'image")
		return
	}
	if action == "update" && !body.Confirm {
		fail(w, 400, "confirmation de la sauvegarde et de l'interruption possible requise")
		return
	}
	var work tasks.Work
	if scope == "image" {
		work = a.options.Installation.ImageCheckWork()
		if action == "update" {
			work = a.options.Installation.ImageUpdateWork(body.Force)
		}
	} else {
		work = a.options.Installation.HostWork(action == "update")
	}
	t, err := a.options.Tasks.Start(a.options.Context, scope+"-"+action, work)
	if err != nil {
		fail(w, 409, err.Error())
		return
	}
	w.Header().Set("Location", "/api/v1/tasks")
	reply(w, 202, t)
}

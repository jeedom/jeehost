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
	if action != "check" && action != "update" && !(scope == "image" && action == "revert") {
		fail(w, 400, "action de maintenance inconnue")
		return
	}
	var body struct {
		Confirm bool   `json:"confirm"`
		Force   bool   `json:"force"`
		Version string `json:"version"`
		Image   string `json:"image"`
	}
	if !readBody(w, r, &body) {
		return
	}
	if (action == "revert" && body.Image == "") || (action != "revert" && body.Image != "") {
		fail(w, 400, "image de l’historique requise uniquement pour un retour arrière")
		return
	}
	if body.Version != "" && (scope != "image" || action != "update" || body.Force) {
		fail(w, 400, "choix de version réservé au remplacement de l’image")
		return
	}
	if body.Force && (scope != "image" || action != "update") {
		fail(w, 400, "recréation forcée réservée à la mise à jour d'image")
		return
	}
	if (action == "update" || action == "revert") && !body.Confirm {
		fail(w, 400, "confirmation de la sauvegarde et de l'interruption possible requise")
		return
	}
	var work tasks.Work
	if scope == "image" {
		work = a.options.Installation.ImageCheckWork()
		if action == "update" {
			work = a.options.Installation.ImageUpdateWork(body.Force)
			if body.Version != "" {
				work = a.options.Installation.ImageVersionWork(body.Version)
			}
		}
		if action == "revert" {
			work = a.options.Installation.ImageRevertWork(body.Image)
		}
	} else {
		work = a.options.Installation.HostWork(action == "update")
	}
	a.startTask(w, scope+"-"+action, work)
}

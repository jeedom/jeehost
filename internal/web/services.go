package web

import (
	"net/http"

	"github.com/jeedom/jeego/internal/deploy"
)

func (a *API) mosquittoAction(w http.ResponseWriter, r *http.Request) {
	if !a.installationAllowed(w) {
		return
	}
	action := r.PathValue("action")
	if err := deploy.ValidateServiceAction(action); err != nil && action != "revert" {
		fail(w, 400, err.Error())
		return
	}
	var body struct {
		Confirm bool   `json:"confirm"`
		Version string `json:"version"`
		Image   string `json:"image"`
	}
	if !readBody(w, r, &body) {
		return
	}
	if (action == "revert" && (body.Image == "" || body.Version != "")) || (action != "revert" && body.Image != "") {
		fail(w, 400, "image de l’historique requise uniquement pour un retour arrière")
		return
	}
	if (action == "remove" || action == "update" || action == "recreate" || action == "revert") && !body.Confirm {
		fail(w, 400, "confirmation de l’interruption du broker requise ; données conservées")
		return
	}
	work := a.options.Installation.MosquittoVersionWork(action, body.Version)
	if action == "revert" {
		work = a.options.Installation.MosquittoRevertWork(body.Image)
	}
	a.startTask(w, "mosquitto-"+action, work)
}

func (a *API) mosquittoLogs(w http.ResponseWriter, r *http.Request) {
	if a.options.Installation == nil {
		fail(w, 409, "services indisponibles")
		return
	}
	logs, err := a.options.Installation.MosquittoLogs(r.Context())
	if err != nil {
		fail(w, 409, err.Error())
		return
	}
	reply(w, 200, map[string]string{"logs": logs})
}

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
	if err := deploy.ValidateServiceAction(action); err != nil {
		fail(w, 400, err.Error())
		return
	}
	var body struct {
		Confirm bool `json:"confirm"`
	}
	if !readBody(w, r, &body) {
		return
	}
	if (action == "remove" || action == "update" || action == "recreate") && !body.Confirm {
		fail(w, 400, "confirmation de l’interruption du broker requise ; données conservées")
		return
	}
	task, err := a.options.Tasks.Start(a.options.Context, "mosquitto-"+action, a.options.Installation.MosquittoWork(action))
	if err != nil {
		fail(w, 409, err.Error())
		return
	}
	w.Header().Set("Location", "/api/v1/tasks")
	reply(w, 202, task)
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

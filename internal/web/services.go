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
		Confirm bool   `json:"confirm"`
		Version string `json:"version"`
	}
	if !readBody(w, r, &body) {
		return
	}
	if (action == "remove" || action == "update" || action == "recreate") && !body.Confirm {
		fail(w, 400, "confirmation de l’interruption du broker requise ; données conservées")
		return
	}
	a.startTask(w, "mosquitto-"+action, a.options.Installation.MosquittoVersionWork(action, body.Version))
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

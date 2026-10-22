package web

import (
	"net/http"

	"github.com/jeedom/jeego/internal/deploy"
)

func (a *API) reset(w http.ResponseWriter, r *http.Request) {
	if !a.installationAllowed(w) {
		return
	}
	var body deploy.ResetRequest
	if !readBody(w, r, &body) {
		return
	}
	if err := body.Validate(); err != nil || body.InstanceID == "" {
		fail(w, 400, "Saisissez RESET et confirmez l'instance affichée, ou reprenez le reset enregistré")
		return
	}
	t, err := a.options.Tasks.Start(a.options.Context, "jeedom-reset", a.options.Installation.ResetWork(body))
	if err != nil {
		fail(w, 409, err.Error())
		return
	}
	w.Header().Set("Location", "/api/v1/tasks")
	reply(w, 202, t)
}

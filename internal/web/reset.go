package web

import (
	"net/http"

	"github.com/jeedom/jeehost/internal/deploy"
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
	a.startTask(w, "jeedom-reset", a.options.Installation.ResetWork(body))
}

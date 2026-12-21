package web

import (
	"net/http"

	"github.com/jeedom/jeehost/internal/deploy"
)

func (a *API) rescue(w http.ResponseWriter, r *http.Request) {
	if !a.installationAllowed(w) {
		return
	}
	if r.Method == http.MethodGet {
		reply(w, 200, a.options.Installation.LastDiagnosis())
		return
	}
	var body deploy.RescueRequest
	if !readBody(w, r, &body) {
		return
	}
	if err := body.Validate(); err != nil {
		fail(w, 400, err.Error())
		return
	}
	a.startTask(w, "jeedom-rescue-"+body.Action, a.options.Installation.RescueWork(body))
}

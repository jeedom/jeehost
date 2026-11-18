package web

import (
	"net/http"

	"github.com/jeedom/jeego/internal/deploy"
)

func (a *API) externalAction(w http.ResponseWriter, r *http.Request) {
	if !a.installationAllowed(w) {
		return
	}
	var request deploy.ExternalRequest
	if !readBody(w, r, &request) {
		return
	}
	action := r.PathValue("action")
	if err := deploy.ValidateExternalRequest(action, request); err != nil {
		fail(w, 400, err.Error())
		return
	}
	a.startTask(w, "docker-"+action, a.options.Installation.ExternalWork(action, request))
}

func (a *API) externalLogs(w http.ResponseWriter, r *http.Request) {
	if a.options.Installation == nil {
		fail(w, 409, "services indisponibles")
		return
	}
	select {
	case a.logReaders <- struct{}{}:
		defer func() { <-a.logReaders }()
	default:
		fail(w, 429, "trop de lectures simultanées")
		return
	}
	before, ok := logPageQuery(w, r)
	if !ok {
		return
	}
	snapshot, err := a.options.Installation.ExternalLogs(r.Context(), r.PathValue("id"), before...)
	if err != nil {
		fail(w, 409, err.Error())
		return
	}
	reply(w, 200, snapshot)
}

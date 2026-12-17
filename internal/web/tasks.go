package web

import (
	"net/http"

	"github.com/jeedom/jeehost/internal/tasks"
)

// Task work always uses the service context, so a disconnected browser cannot
// cancel an accepted operation. Routes keep their own input and access checks.
func (a *API) startTask(w http.ResponseWriter, kind string, work tasks.Work) {
	task, err := a.options.Tasks.Start(a.options.Context, kind, work)
	if err != nil {
		fail(w, http.StatusConflict, err.Error())
		return
	}
	w.Header().Set("Location", "/api/v1/tasks")
	reply(w, http.StatusAccepted, task)
}

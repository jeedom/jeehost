package web

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/jeedom/jeego/internal/lock"
	"github.com/jeedom/jeego/internal/tasks"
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

func (a *API) diagnostic(w http.ResponseWriter, r *http.Request) {
	if a.options.Snapshot().Observation {
		fail(w, 409, "Observation seule : corrigez la configuration ou l'état avant une opération")
		return
	}
	if r.Header.Get("Content-Type") != "application/json" {
		fail(w, 415, "Content-Type application/json requis")
		return
	}
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2048))
	d.DisallowUnknownFields()
	var body struct{}
	if d.Decode(&body) != nil || !errors.Is(d.Decode(new(any)), io.EOF) {
		fail(w, 400, "Corps JSON invalide ; objet vide attendu")
		return
	}
	t, err := a.options.Tasks.Start(a.options.Context, "diagnostic", a.options.Diagnostic)
	if errors.Is(err, lock.ErrBusy) {
		fail(w, 409, err.Error())
		return
	}
	if err != nil {
		fail(w, 500, err.Error())
		return
	}
	w.Header().Set("Location", "/api/v1/tasks")
	reply(w, 202, t)
}

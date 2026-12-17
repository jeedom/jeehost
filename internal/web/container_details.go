package web

import (
	"errors"
	"net/http"

	"github.com/jeedom/jeehost/internal/deploy"
	"github.com/jeedom/jeehost/internal/docker"
	"github.com/jeedom/jeehost/internal/lock"
)

func (a *API) containerDetails(w http.ResponseWriter, r *http.Request) {
	if a.options.Installation == nil {
		fail(w, 409, "configuration Docker indisponible")
		return
	}
	details, err := a.options.Installation.ContainerDetails(r.Context(), r.PathValue("id"))
	if err != nil {
		code := http.StatusServiceUnavailable
		switch {
		case errors.Is(err, deploy.ErrContainerID):
			code = http.StatusBadRequest
		case errors.Is(err, docker.ErrNotFound), errors.Is(err, docker.ErrEnvironmentNotFound):
			code = http.StatusNotFound
		case errors.Is(err, lock.ErrBusy):
			code = http.StatusConflict
		}
		fail(w, code, err.Error())
		return
	}
	reply(w, http.StatusOK, details)
}

func (a *API) containerEnvironmentValue(w http.ResponseWriter, r *http.Request) {
	if a.options.Installation == nil {
		fail(w, 409, "configuration Docker indisponible")
		return
	}
	var body struct {
		Index *int   `json:"index"`
		Name  string `json:"name"`
	}
	if !readBody(w, r, &body) {
		return
	}
	if body.Index == nil || *body.Index < 0 || body.Name == "" {
		fail(w, 400, "variable d’environnement requise")
		return
	}
	value, err := a.options.Installation.ContainerEnvironmentValue(r.Context(), r.PathValue("id"), *body.Index, body.Name)
	if err != nil {
		code := http.StatusServiceUnavailable
		switch {
		case errors.Is(err, deploy.ErrContainerID):
			code = http.StatusBadRequest
		case errors.Is(err, docker.ErrNotFound), errors.Is(err, docker.ErrEnvironmentNotFound):
			code = http.StatusNotFound
		case errors.Is(err, lock.ErrBusy):
			code = http.StatusConflict
		}
		fail(w, code, err.Error())
		return
	}
	reply(w, http.StatusOK, map[string]any{"index": *body.Index, "name": body.Name, "value": value})
}

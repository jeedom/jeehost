package web

import (
	"errors"
	"net/http"

	"github.com/jeedom/jeego/internal/deploy"
	"github.com/jeedom/jeego/internal/docker"
	"github.com/jeedom/jeego/internal/lock"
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
		case errors.Is(err, docker.ErrNotFound):
			code = http.StatusNotFound
		case errors.Is(err, lock.ErrBusy):
			code = http.StatusConflict
		}
		fail(w, code, err.Error())
		return
	}
	reply(w, http.StatusOK, details)
}

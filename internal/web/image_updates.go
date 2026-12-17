package web

import (
	"net/http"

	"github.com/jeedom/jeehost/internal/deploy"
)

func (a *API) checkImages(w http.ResponseWriter, r *http.Request) {
	if !a.installationAllowed(w) {
		return
	}
	var body struct{}
	if !readBody(w, r, &body) {
		return
	}
	a.startTask(w, "images-check", a.options.Installation.ImagesCheckWork())
}

func (a *API) setImageAutomatic(w http.ResponseWriter, r *http.Request) {
	if !a.installationAllowed(w) {
		return
	}
	var body struct {
		Target string `json:"target"`
		deploy.ImageUpdatePolicy
	}
	if !readBody(w, r, &body) {
		return
	}
	if err := body.ImageUpdatePolicy.Validate(); err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	a.startTask(w, "images-settings", a.options.Installation.ImageUpdatePolicyWork(body.Target, body.ImageUpdatePolicy))
}

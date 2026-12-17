package web

import (
	"net/http"
	"time"

	"github.com/jeedom/jeehost/internal/deploy"
)

func (a *API) accounts(w http.ResponseWriter, r *http.Request) {
	if !a.installationAllowed(w) {
		return
	}
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(40 * time.Second))
	result, err := a.options.Installation.Accounts(r.Context())
	if err != nil {
		fail(w, 409, err.Error())
		return
	}
	reply(w, 200, result)
}

func (a *API) resetPassword(w http.ResponseWriter, r *http.Request) {
	if !a.installationAllowed(w) {
		return
	}
	var body deploy.PasswordRequest
	if !readBody(w, r, &body) {
		return
	}
	if err := body.Validate(); err != nil {
		fail(w, 400, err.Error())
		return
	}
	// Keep the credential out of persisted task results and finish an accepted
	// change using the service context if the browser disconnects.
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(65 * time.Second))
	password, err := a.options.Installation.ResetPassword(a.options.Context, body)
	if err != nil {
		fail(w, 409, err.Error())
		return
	}
	reply(w, 200, map[string]string{"password": password})
}

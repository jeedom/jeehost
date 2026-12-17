package web

import (
	"errors"
	"net/http"
	"time"

	"github.com/jeedom/jeehost/internal/auth"
)

const recoveryCookie = "__Host-jeehost_recovery"

func recoveryFailure(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, auth.ErrRecoveryUnavailable):
		fail(w, 404, err.Error())
	case errors.Is(err, auth.ErrRecovery):
		fail(w, 403, err.Error())
	case errors.Is(err, auth.ErrRecoveryBusy):
		fail(w, 409, err.Error())
	case errors.Is(err, auth.ErrRecoveryCooldown):
		w.Header().Set("Retry-After", "240")
		fail(w, 429, err.Error())
	case errors.Is(err, auth.ErrLimited):
		w.Header().Set("Retry-After", "60")
		fail(w, 429, err.Error())
	default:
		authFailure(w, err)
	}
}
func (a *API) recoveryStart(w http.ResponseWriter, r *http.Request) {
	var body struct{}
	if !readBody(w, r, &body) {
		return
	}
	if a.options.Recovery == nil {
		fail(w, 404, "Récupération par bouton indisponible sur cette box")
		return
	}
	token, status, err := a.options.Recovery.Start(peer(r))
	if err != nil {
		recoveryFailure(w, err)
		return
	}
	setPrivateCookie(w, recoveryCookie, token, status.Expires.Add(auth.RecoveryGrantLifetime))
	reply(w, 200, status)
}
func (a *API) recoveryStatus(w http.ResponseWriter, r *http.Request) {
	if a.options.Recovery == nil {
		fail(w, 404, "Récupération par bouton indisponible sur cette box")
		return
	}
	status, err := a.options.Recovery.Status(cookieToken(r, recoveryCookie))
	if err != nil {
		recoveryFailure(w, err)
		return
	}
	reply(w, 200, status)
}
func (a *API) recoveryFinish(w http.ResponseWriter, r *http.Request) {
	var body struct{}
	if !readBody(w, r, &body) {
		return
	}
	if a.options.Recovery == nil {
		fail(w, 404, "Récupération par bouton indisponible sur cette box")
		return
	}
	// A disconnected browser must not interrupt a password update already begun.
	password, err := a.options.Recovery.Finish(a.options.Context, cookieToken(r, recoveryCookie), r.Header.Get("X-Jeehost-Recovery"))
	if err != nil {
		recoveryFailure(w, err)
		return
	}
	setPrivateCookie(w, recoveryCookie, "", time.Time{})
	setPrivateCookie(w, sessionCookie, "", time.Time{})
	reply(w, 200, map[string]string{"password": password})
}
func (a *API) recoveryCancel(w http.ResponseWriter, r *http.Request) {
	var body struct{}
	if !readBody(w, r, &body) {
		return
	}
	if a.options.Recovery == nil {
		fail(w, 404, "Récupération indisponible")
		return
	}
	if err := a.options.Recovery.Cancel(cookieToken(r, recoveryCookie), r.Header.Get("X-Jeehost-Recovery")); err != nil {
		recoveryFailure(w, err)
		return
	}
	setPrivateCookie(w, recoveryCookie, "", time.Time{})
	reply(w, 200, map[string]bool{"cancelled": true})
}
func (a *API) recoveryButton(w http.ResponseWriter, r *http.Request) {
	if !trustedLocal(r) {
		fail(w, 403, "Événement réservé au bouton local")
		return
	}
	var body struct {
		Action string `json:"action"`
		Seen   int    `json:"seen"`
	}
	if !readBody(w, r, &body) {
		return
	}
	if (body.Action != "pressed" && body.Action != "released") || body.Seen < 0 || body.Seen > 86400 {
		fail(w, 400, "Événement bouton invalide")
		return
	}
	handled := a.options.Recovery != nil && a.options.Recovery.Button(body.Action, body.Seen)
	reply(w, 200, map[string]bool{"handled": handled})
}
func recoveryPublicPath(path string) bool {
	switch path {
	case "/api/v1/auth/recovery/start", "/api/v1/auth/recovery/status", "/api/v1/auth/recovery/finish", "/api/v1/auth/recovery/cancel":
		return true
	}
	return false
}

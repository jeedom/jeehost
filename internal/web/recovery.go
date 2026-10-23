package web

import (
	"errors"
	"net/http"
	"time"

	"github.com/jeedom/jeego/internal/auth"
)

const recoveryCookie = "__Host-jeego_recovery"

func recoveryToken(r *http.Request) string {
	var token string
	for _, c := range r.Cookies() {
		if c.Name == recoveryCookie {
			if token != "" {
				return ""
			}
			token = c.Value
		}
	}
	return token
}
func setRecoveryCookie(w http.ResponseWriter, token string, expires time.Time) {
	age := int(time.Until(expires).Seconds())
	if token == "" {
		age = -1
		expires = time.Unix(1, 0)
	}
	http.SetCookie(w, &http.Cookie{Name: recoveryCookie, Value: token, Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode, MaxAge: age, Expires: expires})
}
func recoveryFailure(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, auth.ErrRecovery):
		fail(w, 403, err.Error())
	case errors.Is(err, auth.ErrRecoveryBusy):
		fail(w, 409, err.Error())
	default:
		authFailure(w, err)
	}
}
func (a *API) recoveryStart(w http.ResponseWriter, r *http.Request) {
	var body struct{}
	if !readBody(w, r, &body) {
		return
	}
	if !a.options.Recovery.Enabled() {
		fail(w, 404, "Récupération par bouton indisponible sur cette box")
		return
	}
	token, status, err := a.options.Recovery.Start(peer(r))
	if err != nil {
		recoveryFailure(w, err)
		return
	}
	setRecoveryCookie(w, token, status.Expires)
	reply(w, 200, status)
}
func (a *API) recoveryStatus(w http.ResponseWriter, r *http.Request) {
	if !a.options.Recovery.Enabled() {
		fail(w, 404, "Récupération par bouton indisponible sur cette box")
		return
	}
	status, err := a.options.Recovery.Status(recoveryToken(r))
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
	if !a.options.Recovery.Enabled() {
		fail(w, 404, "Récupération par bouton indisponible sur cette box")
		return
	}
	// A disconnected browser must not interrupt a password update already begun.
	password, err := a.options.Recovery.Finish(a.options.Context, recoveryToken(r), r.Header.Get("X-Jeego-Recovery"))
	if err != nil {
		recoveryFailure(w, err)
		return
	}
	setRecoveryCookie(w, "", time.Time{})
	setSessionCookie(w, "", time.Time{})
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
	if err := a.options.Recovery.Cancel(recoveryToken(r), r.Header.Get("X-Jeego-Recovery")); err != nil {
		recoveryFailure(w, err)
		return
	}
	setRecoveryCookie(w, "", time.Time{})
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

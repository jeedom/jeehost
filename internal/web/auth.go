package web

import (
	"context"
	"crypto/subtle"
	"errors"
	"net"
	"net/http"
	"strconv"
	"time"

	"github.com/jeedom/jeehost/internal/auth"
)

const sessionCookie = "__Host-jeehost_session"

type sessionKey struct{}

func currentSession(r *http.Request) auth.Session {
	s, _ := r.Context().Value(sessionKey{}).(auth.Session)
	return s
}
func trustedLocal(r *http.Request) bool {
	addr, ok := r.Context().Value(http.LocalAddrContextKey).(net.Addr)
	return ok && addr.Network() == "unix"
}
func (a *API) requestSession(r *http.Request) (auth.Session, bool) {
	return a.options.Auth.Lookup(cookieToken(r, sessionCookie))
}
func (a *API) session(w http.ResponseWriter, r *http.Request) {
	s := currentSession(r)
	if s.ID == "" {
		reply(w, 200, map[string]any{"authenticated": false, "recovery_available": a.options.Recovery.Enabled()})
		return
	}
	reply(w, 200, a.sessionInfo(s))
}
func (a *API) sessionInfo(s auth.Session) map[string]any {
	return map[string]any{"authenticated": true, "username": "root", "expires_at": s.Expires, "csrf_token": s.CSRF, "must_change_password": s.MustChangePassword, "ssh_keys_available": a.options.SSHKeys != nil, "recovery_available": a.options.Recovery.Enabled()}
}
func peer(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
func authFailure(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, auth.ErrLimited):
		w.Header().Set("Retry-After", strconv.FormatInt(int64(auth.LoginAttemptWindow/time.Second), 10))
		fail(w, 429, err.Error())
	case errors.Is(err, auth.ErrCredentials):
		fail(w, 401, err.Error())
	case errors.Is(err, auth.ErrUnavailable):
		fail(w, 503, err.Error())
	default:
		fail(w, 400, err.Error())
	}
}
func (a *API) login(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if !readBodyLimit(w, r, &body, 4096) {
		return
	}
	if body.Username != "root" {
		authFailure(w, auth.ErrCredentials)
		return
	}
	token, s, err := a.options.Auth.Login(r.Context(), body.Password, peer(r))
	body.Password = ""
	if err != nil {
		authFailure(w, err)
		return
	}
	// Replacing an existing login revokes its previous terminal as well.
	if old := currentSession(r); old.ID != "" {
		if err = a.options.Auth.Logout(old.ID); err != nil {
			_ = a.options.Auth.Logout(s.ID)
			fail(w, 500, "Impossible de renouveler la session")
			return
		}
	}
	setPrivateCookie(w, sessionCookie, token, s.Expires)
	reply(w, 200, a.sessionInfo(s))
}
func (a *API) logout(w http.ResponseWriter, r *http.Request) {
	var body struct{}
	if !readBody(w, r, &body) {
		return
	}
	err := a.options.Auth.Logout(currentSession(r).ID)
	setPrivateCookie(w, sessionCookie, "", time.Time{})
	if err != nil {
		fail(w, 500, "Impossible d’enregistrer la déconnexion")
		return
	}
	reply(w, 200, map[string]bool{"authenticated": false})
}
func (a *API) changeRootPassword(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Current      string `json:"current"`
		Password     string `json:"password"`
		Confirmation string `json:"confirmation"`
	}
	if !readBodyLimit(w, r, &body, 8192) {
		return
	}
	if body.Password != body.Confirmation {
		fail(w, 400, "Les deux nouveaux mots de passe ne correspondent pas")
		return
	}
	err := a.options.Auth.ChangePassword(r.Context(), currentSession(r), body.Current, body.Password, peer(r))
	body.Current = ""
	body.Password = ""
	body.Confirmation = ""
	if err != nil {
		authFailure(w, err)
		return
	}
	setPrivateCookie(w, sessionCookie, "", time.Time{})
	reply(w, 200, map[string]bool{"authenticated": false})
}
func (a *API) consoleTicket(w http.ResponseWriter, r *http.Request) {
	var body struct{}
	if !readBody(w, r, &body) {
		return
	}
	token, err := a.consoles.Ticket(currentSession(r).ID)
	if err != nil {
		fail(w, 409, err.Error())
		return
	}
	reply(w, 200, map[string]string{"ticket": token})
}
func (a *API) console(w http.ResponseWriter, r *http.Request) {
	if trustedLocal(r) {
		fail(w, 403, "Console réservée à une session web")
		return
	}
	a.consoles.Serve(w, r, currentSession(r), a.options.Context)
}
func (a *API) tlsInfo(w http.ResponseWriter, r *http.Request) {
	if a.options.TLS == nil {
		fail(w, 503, "HTTPS indisponible")
		return
	}
	reply(w, 200, a.options.TLS.Info())
}
func (a *API) tlsCertificate(w http.ResponseWriter, r *http.Request) {
	if a.options.TLS == nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/x-x509-ca-cert")
	w.Header().Set("Content-Disposition", `attachment; filename="Jeehost-CA.crt"`)
	_, _ = w.Write(a.options.TLS.Public())
}

// The embedded public assets have one allowlist for both the file server and
// the authentication boundary. Adding a file must not accidentally expose APIs.
func staticPath(path string) bool {
	switch path {
	case "/", "/app.js", "/style.css", "/theme.js", "/xterm.js", "/xterm-fit.js", "/xterm.css", "/jeedom-logo.png", "/jeedom-symbol.png", "/jeedom-symbol.svg",
		"/fonts/lato-400-latin.woff2", "/fonts/lato-700-latin.woff2", "/fonts/lato-900-latin.woff2", "/fonts/raleway-latin.woff2",
		"/fonts/OFL-Lato.txt", "/fonts/OFL-Raleway.txt":
		return true
	}
	return false
}

func publicPath(path string) bool {
	if staticPath(path) || recoveryPublicPath(path) {
		return true
	}
	switch path {
	case "/api/v1/session", "/api/v1/health", "/api/v1/auth/login", "/tls/ca.crt":
		return true
	}
	return false
}
func (a *API) authenticateRequest(w http.ResponseWriter, r *http.Request) (*http.Request, bool) {
	if trustedLocal(r) {
		if s, ok := a.requestSession(r); ok {
			return r.WithContext(context.WithValue(r.Context(), sessionKey{}, s)), true
		}
		s := auth.Session{ID: "local-root", CSRF: a.token}
		return r.WithContext(context.WithValue(r.Context(), sessionKey{}, s)), true
	}
	if r.TLS == nil {
		fail(w, 426, "Utilisez HTTPS pour accéder à Jeehost")
		return r, false
	}
	s, ok := a.requestSession(r)
	if !ok && !publicPath(r.URL.Path) {
		fail(w, 401, "Connectez-vous à Jeehost")
		return r, false
	}
	if ok && s.MustChangePassword && !publicPath(r.URL.Path) && r.URL.Path != "/api/v1/auth/password" && r.URL.Path != "/api/v1/auth/logout" {
		reply(w, 403, map[string]any{"error": "Remplacez le mot de passe usine avant de continuer", "must_change_password": true})
		return r, false
	}
	return r.WithContext(context.WithValue(r.Context(), sessionKey{}, s)), true
}
func sameCSRF(r *http.Request) bool {
	return subtle.ConstantTimeCompare([]byte(r.Header.Get("X-Jeehost-CSRF")), []byte(currentSession(r).CSRF)) == 1 && currentSession(r).CSRF != ""
}

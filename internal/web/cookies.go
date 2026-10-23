package web

import (
	"net/http"
	"time"
)

// Reject duplicates even if the first cookie is empty. Session and recovery
// credentials use the same host-only, HTTPS-only cookie policy.
func cookieToken(r *http.Request, name string) string {
	var token string
	found := false
	for _, cookie := range r.Cookies() {
		if cookie.Name == name {
			if found {
				return ""
			}
			found, token = true, cookie.Value
		}
	}
	return token
}
func setPrivateCookie(w http.ResponseWriter, name, token string, expires time.Time) {
	age := int(time.Until(expires).Seconds())
	if token == "" {
		age = -1
		expires = time.Unix(1, 0)
	}
	http.SetCookie(w, &http.Cookie{Name: name, Value: token, Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode, MaxAge: age, Expires: expires})
}

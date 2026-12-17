package web

import (
	"net/http"

	"github.com/jeedom/jeehost/internal/sshkeys"
)

func (a *API) sshKeys(w http.ResponseWriter, r *http.Request) {
	if a.options.SSHKeys == nil {
		fail(w, 503, "Gestion des clés SSH indisponible")
		return
	}
	keys, err := a.options.SSHKeys.List()
	if err != nil {
		fail(w, 409, err.Error())
		return
	}
	reply(w, 200, map[string]any{"keys": keys})
}
func (a *API) sshKeyAdd(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Current   string `json:"current"`
		Name      string `json:"name"`
		PublicKey string `json:"public_key"`
	}
	if !readBodyLimit(w, r, &body, 20<<10) {
		return
	}
	if a.options.SSHKeys == nil {
		fail(w, 503, "Gestion des clés SSH indisponible")
		return
	}
	var key sshkeys.Key
	err := a.options.Auth.Authorize(a.options.Context, currentSession(r), body.Current, peer(r), func() error {
		var err error
		key, err = a.options.SSHKeys.Add(body.Name, body.PublicKey)
		return err
	})
	body.Current = ""
	if err != nil {
		authFailure(w, err)
		return
	}
	reply(w, 200, key)
}
func (a *API) sshKeyGenerate(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Current    string `json:"current"`
		Name       string `json:"name"`
		Passphrase string `json:"passphrase"`
	}
	if !readBodyLimit(w, r, &body, 8192) {
		return
	}
	if a.options.SSHKeys == nil {
		fail(w, 503, "Gestion des clés SSH indisponible")
		return
	}
	var key sshkeys.Key
	var private []byte
	passphrase := []byte(body.Passphrase)
	defer clear(passphrase)
	err := a.options.Auth.Authorize(a.options.Context, currentSession(r), body.Current, peer(r), func() error {
		var err error
		key, private, err = a.options.SSHKeys.Generate(body.Name, passphrase)
		return err
	})
	body.Current = ""
	body.Passphrase = ""
	defer clear(private)
	if err != nil {
		authFailure(w, err)
		return
	}
	reply(w, 200, map[string]any{"key": key, "private_key": string(private)})
}
func (a *API) sshKeyDelete(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Current     string `json:"current"`
		Fingerprint string `json:"fingerprint"`
	}
	if !readBody(w, r, &body) {
		return
	}
	if a.options.SSHKeys == nil {
		fail(w, 503, "Gestion des clés SSH indisponible")
		return
	}
	err := a.options.Auth.Authorize(a.options.Context, currentSession(r), body.Current, peer(r), func() error { return a.options.SSHKeys.Remove(body.Fingerprint) })
	body.Current = ""
	if err != nil {
		authFailure(w, err)
		return
	}
	reply(w, 200, map[string]bool{"deleted": true})
}

package web

import (
	"context"
	"net/http"
	"time"

	"github.com/jeedom/jeego/internal/host"
	"github.com/jeedom/jeego/internal/logaccess"
	"github.com/jeedom/jeego/internal/logs"
	"github.com/jeedom/jeego/internal/service"
)

func logPageQuery(w http.ResponseWriter, r *http.Request) ([]string, bool) {
	before, err := logs.PageQuery(r.URL.Query())
	if err != nil {
		fail(w, 400, err.Error())
		return nil, false
	}
	return before, true
}

// acquireLogReader bounds concurrent log readers across tabs/clients (shared
// with the machine API) without delaying /status or the watchdog. A reader
// never becomes a persistent server-side stream. The caller defers release.
func (a *API) acquireLogReader(w http.ResponseWriter) (release func(), ok bool) {
	select {
	case a.logReaders <- struct{}{}:
		return func() { <-a.logReaders }, true
	default:
		fail(w, 429, logaccess.ErrBusy.Error())
		return nil, false
	}
}

func (a *API) logs(w http.ResponseWriter, r *http.Request) {
	release, ok := a.acquireLogReader(w)
	if !ok {
		return
	}
	defer release()
	var result logs.Snapshot
	var err error
	before, ok := logPageQuery(w, r)
	if !ok {
		return
	}
	source := r.URL.Query().Get("source")
	switch {
	case host.IsJournalSource(source):
		if !a.hostAllowed(w, false) {
			return
		}
		if len(before) > 0 {
			result, err = a.options.Host.LogPage(r.Context(), source, before[0])
		} else {
			result, err = a.options.Host.Logs(r.Context(), source)
		}
	case source == "jeedom":
		if a.options.Installation == nil {
			fail(w, 409, "journaux des conteneurs indisponibles")
			return
		}
		result, err = a.options.Installation.LogSnapshot(r.Context(), source, before...)
	default:
		fail(w, 400, "source de journaux inconnue")
		return
	}
	if err != nil {
		fail(w, 409, err.Error())
		return
	}
	reply(w, 200, result)
}

func (a *API) setLogLevel(w http.ResponseWriter, r *http.Request) {
	if !a.hostAllowed(w, true) {
		return
	}
	if a.options.LogLevels == nil {
		fail(w, http.StatusConflict, "réglages de journalisation indisponibles")
		return
	}
	var body struct {
		Level logs.Level `json:"level"`
	}
	if !readBody(w, r, &body) {
		return
	}
	if !body.Level.Valid() {
		fail(w, http.StatusBadRequest, "niveau de journalisation invalide")
		return
	}
	if err := a.options.LogLevels.Set(body.Level); err != nil {
		fail(w, http.StatusConflict, "enregistrement du niveau de journalisation impossible")
		return
	}
	reply(w, http.StatusOK, body)
}

func (a *API) journalRetention(w http.ResponseWriter, r *http.Request) {
	save := r.Method == http.MethodPost
	if !a.hostAllowed(w, save) {
		return
	}
	policy := a.options.Journal
	if policy == nil {
		fail(w, http.StatusConflict, "Conservation indisponible sur cette installation")
		return
	}
	if save {
		var settings service.JournalRetention
		if !readBody(w, r, &settings) {
			return
		}
		if err := settings.Validate(); err != nil {
			fail(w, 400, err.Error())
			return
		}
		ctx, cancel := context.WithTimeout(a.options.Context, 24*time.Second)
		defer cancel()
		if err := policy.Save(ctx, settings); err != nil {
			fail(w, 409, err.Error())
			return
		}
	}
	a.journalStatus(w)
}
func (a *API) journalVerbose(w http.ResponseWriter, r *http.Request) {
	if !a.hostAllowed(w, true) {
		return
	}
	policy := a.options.Journal
	if policy == nil {
		fail(w, 409, "Conservation indisponible sur cette installation")
		return
	}
	var input struct {
		Enabled *bool `json:"enabled"`
	}
	if !readBody(w, r, &input) {
		return
	}
	if input.Enabled == nil {
		fail(w, 400, "Activation requise")
		return
	}
	ctx, cancel := context.WithTimeout(a.options.Context, 24*time.Second)
	defer cancel()
	if err := policy.SetVerbose(ctx, *input.Enabled); err != nil {
		fail(w, 409, err.Error())
		return
	}
	a.journalStatus(w)
}

func (a *API) journalStatus(w http.ResponseWriter) {
	status, err := a.options.Journal.Status(a.hostMutationBlock() == "")
	if err != nil {
		fail(w, http.StatusConflict, err.Error())
		return
	}
	reply(w, http.StatusOK, status)
}

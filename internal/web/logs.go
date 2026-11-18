package web

import (
	"net/http"

	"github.com/jeedom/jeego/internal/host"
	"github.com/jeedom/jeego/internal/logs"
)

func logPageQuery(w http.ResponseWriter, r *http.Request) ([]string, bool) {
	before, err := logs.PageQuery(r.URL.Query())
	if err != nil {
		fail(w, 400, err.Error())
		return nil, false
	}
	return before, true
}

func (a *API) logs(w http.ResponseWriter, r *http.Request) {
	// Bound concurrent readers across tabs/clients without delaying /status or
	// the watchdog. A reader never becomes a persistent server-side stream.
	select {
	case a.logReaders <- struct{}{}:
		defer func() { <-a.logReaders }()
	default:
		fail(w, 429, "trop de lectures simultanées ; réessayez dans un instant")
		return
	}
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
	case source == "jeedom" || source == "mosquitto":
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

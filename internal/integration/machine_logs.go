package integration

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/jeedom/jeego/internal/lock"
	"github.com/jeedom/jeego/internal/logaccess"
	"github.com/jeedom/jeego/internal/logs"
)

func (a *API) machineLogRoutes(route func(string, map[string]http.HandlerFunc)) {
	if a.options.Logs == nil {
		return
	}
	route("/logs/sources", map[string]http.HandlerFunc{"GET": a.logSources})
	route("/logs/excerpt", map[string]http.HandlerFunc{"GET": a.logExcerpt})
	route("/logs/archive", map[string]http.HandlerFunc{"GET": a.logArchive})
}

func (a *API) logSources(w http.ResponseWriter, _ *http.Request) {
	if a.options.ManagementActivity != nil {
		a.options.ManagementActivity()
	}
	s := a.options.Snapshot()
	reply(w, 200, map[string]any{"items": a.options.Logs.Sources(s.Services, s.Docker)})
}

func (a *API) logExcerpt(w http.ResponseWriter, r *http.Request) {
	before, err := pageQuery(w, r)
	if err != nil {
		return
	}
	if !a.acquireLogReader(w) {
		return
	}
	defer a.releaseLogReader()
	s := a.options.Snapshot()
	excerpt, err := a.options.Logs.Read(r.Context(), s.Services, s.Docker, r.URL.Query().Get("source"), before...)
	switch {
	case errors.Is(err, logaccess.ErrUnknown):
		fail(w, 404, "unknown_log_source", err.Error())
	case err != nil:
		fail(w, 409, "logs_unavailable", "Lecture de cette source indisponible.")
	default:
		if len(before) == 0 {
			excerpt = logs.CompleteTail(excerpt)
			var output logs.Buffer
			_, _ = output.Write([]byte(logs.Redact(excerpt.Logs)))
			result := output.Snapshot()
			result.Truncated = result.Truncated || excerpt.Truncated
			reply(w, 200, result)
			return
		}
		// Apply the machine API's masking to whole lines, then bound the
		// response again in case redaction enlarged it.
		excerpt.Logs = logs.Redact(excerpt.Logs)
		if len(excerpt.Logs) > logs.MaxBytes {
			// Keep the cursor for the earliest displayed entry by omitting
			// this unusually large result as a whole.
			excerpt.Logs = "[Extrait trop volumineux après masquage]"
			excerpt.Truncated = true
		}
		reply(w, 200, excerpt)
	}
}

func (a *API) serviceLogPage(w http.ResponseWriter, r *http.Request, id, before string) {
	if !available(w, a.options.Installation != nil, "Journaux de service indisponibles") || !a.acquireLogReader(w) {
		return
	}
	defer a.releaseLogReader()
	member := r.URL.Query().Get("container")
	var page logs.Snapshot
	var err error
	if id == "mosquitto" {
		if member != "" && member != "broker" {
			fail(w, 400, "unknown_service", "Conteneur de service inconnu")
			return
		}
		page, err = a.options.Installation.LogSnapshot(r.Context(), id, before)
	} else {
		page, err = a.options.Installation.ServiceLogSnapshot(r.Context(), id, member, before)
	}
	if err != nil {
		fail(w, 409, "service_unavailable", err.Error())
		return
	}
	reply(w, 200, page)
}

func pageQuery(w http.ResponseWriter, r *http.Request) ([]string, error) {
	before, err := logs.PageQuery(r.URL.Query())
	if err != nil {
		fail(w, 400, "invalid_log_cursor", err.Error())
	}
	return before, err
}

func (a *API) acquireLogReader(w http.ResponseWriter) bool {
	if a.options.Logs == nil {
		fail(w, 409, "logs_unavailable", "Lecture des journaux indisponible.")
		return false
	}
	select {
	case a.options.Logs.Readers <- struct{}{}:
		return true
	default:
		fail(w, 429, "logs_busy", logaccess.ErrBusy.Error())
		return false
	}
}

func (a *API) releaseLogReader() {
	<-a.options.Logs.Readers
}

func (a *API) logArchive(w http.ResponseWriter, r *http.Request) {
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(90 * time.Second))
	f, err := a.options.Logs.Export(r.Context())
	switch {
	case errors.Is(err, logaccess.ErrBusy):
		fail(w, 429, "logs_busy", "Un export est déjà en cours.")
	case errors.Is(err, lock.ErrBusy):
		fail(w, 409, "operation_conflict", "Une opération est en cours ; réessayez après sa fin.")
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		fail(w, 504, "logs_timeout", "Export trop long ou interrompu ; réessayez.")
	case err != nil:
		fail(w, 503, "logs_unavailable", "Création de l’archive impossible.")
	default:
		defer f.Close()
		w.Header().Set("Content-Type", "application/zip")
		http.ServeContent(w, r, "jeego-logs.zip", time.Time{}, f)
	}
}

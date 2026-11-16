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
	select {
	case a.options.Logs.Readers <- struct{}{}:
		defer func() { <-a.options.Logs.Readers }()
	default:
		fail(w, 429, "logs_busy", logaccess.ErrBusy.Error())
		return
	}
	s := a.options.Snapshot()
	excerpt, err := a.options.Logs.Read(r.Context(), s.Services, s.Docker, r.URL.Query().Get("source"))
	switch {
	case errors.Is(err, logaccess.ErrUnknown):
		fail(w, 404, "unknown_log_source", err.Error())
	case err != nil:
		fail(w, 409, "logs_unavailable", "Lecture de cette source indisponible.")
	default:
		excerpt = logs.CompleteTail(excerpt)
		// The machine API crosses the host/Jeedom boundary. Use the same
		// best-effort masking as for the support archive and keep the live cap.
		var output logs.Buffer
		_, _ = output.Write([]byte(logs.Redact(excerpt.Logs)))
		result := output.Snapshot()
		result.Truncated = result.Truncated || excerpt.Truncated
		reply(w, 200, result)
	}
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

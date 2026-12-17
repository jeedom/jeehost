package integration

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/jeedom/jeehost/internal/lock"
	"github.com/jeedom/jeehost/internal/logaccess"
	"github.com/jeedom/jeehost/internal/logs"
	"github.com/jeedom/jeehost/internal/service"
)

type journalPolicy interface {
	Status(bool) (service.JournalRetentionStatus, error)
	Save(context.Context, service.JournalRetention) error
	SetVerbose(context.Context, bool) error
}

func (a *API) machineLogRoutes(route func(string, map[string]http.HandlerFunc)) {
	if a.options.Logs == nil {
		return
	}
	route("/logs/sources", map[string]http.HandlerFunc{"GET": a.logSources})
	if a.options.Journal != nil {
		route("/logs/retention", map[string]http.HandlerFunc{"GET": a.logRetention, "POST": a.logRetention})
		route("/logs/retention/verbose", map[string]http.HandlerFunc{"POST": a.logVerbose})
	}
	route("/logs/excerpt", map[string]http.HandlerFunc{"GET": a.logExcerpt})
	route("/logs/archive", map[string]http.HandlerFunc{"GET": a.logArchive})
}

func (a *API) logSources(w http.ResponseWriter, _ *http.Request) {
	if a.options.ManagementActivity != nil {
		a.options.ManagementActivity()
	}
	s := a.options.Snapshot()
	reply(w, 200, map[string]any{"items": a.options.Logs.Sources(s.Services, s.Docker), "retention_supported": a.options.Journal != nil})
}

func (a *API) logRetention(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPost {
		if !a.settingsWritable(w) {
			return
		}
		var settings service.JournalRetention
		if !body(w, r, &settings) {
			return
		}
		if err := settings.Validate(); err != nil {
			fail(w, 400, "invalid_request", err.Error())
			return
		}
		// Journald may take longer than the ordinary machine API write deadline.
		_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(30 * time.Second))
		ctx, cancel := context.WithTimeout(a.options.Context, 24*time.Second)
		defer cancel()
		if err := a.options.Journal.Save(ctx, settings); err != nil {
			fail(w, 409, "operation_conflict", err.Error())
			return
		}
	}
	a.logRetentionStatus(w)
}

func (a *API) logVerbose(w http.ResponseWriter, r *http.Request) {
	if !a.settingsWritable(w) {
		return
	}
	var input struct {
		Enabled *bool `json:"enabled"`
	}
	if !body(w, r, &input) {
		return
	}
	if input.Enabled == nil {
		fail(w, 400, "invalid_request", "Activation requise")
		return
	}
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(30 * time.Second))
	ctx, cancel := context.WithTimeout(a.options.Context, 24*time.Second)
	defer cancel()
	if err := a.options.Journal.SetVerbose(ctx, *input.Enabled); err != nil {
		fail(w, 409, "operation_conflict", err.Error())
		return
	}
	a.logRetentionStatus(w)
}

func (a *API) logRetentionStatus(w http.ResponseWriter) {
	code, _ := a.settingsWriteBlock()
	status, err := a.options.Journal.Status(code == "")
	if err != nil {
		fail(w, 503, "settings_unavailable", err.Error())
		return
	}
	reply(w, 200, status)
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
		reply(w, 200, machineLogSnapshot(excerpt, len(before) > 0))
	}
}

// machineLogSnapshot applies the machine API's masking to every log excerpt it
// returns: the API key lives in the Jeedom container, so any plugin can call
// these routes. Paged results keep their cursor and drop an oversized page as
// a whole; tails drop their first partial line before masking and are bounded
// again because redaction can enlarge them.
func machineLogSnapshot(excerpt logs.Snapshot, paged bool) logs.Snapshot {
	if !paged {
		excerpt = logs.CompleteTail(excerpt)
		var output logs.Buffer
		_, _ = output.Write([]byte(logs.Redact(excerpt.Logs)))
		result := output.Snapshot()
		result.Truncated = result.Truncated || excerpt.Truncated
		return result
	}
	excerpt.Logs = logs.Redact(excerpt.Logs)
	if len(excerpt.Logs) > logs.MaxBytes {
		// Keep the cursor for the earliest displayed entry by omitting
		// this unusually large result as a whole.
		excerpt.Logs = "[Extrait trop volumineux après masquage]"
		excerpt.Truncated = true
	}
	return excerpt
}

func (a *API) serviceLogPage(w http.ResponseWriter, r *http.Request, id, before string) {
	source := a.dockerLogs()
	if !available(w, source != nil, "Journaux de service indisponibles") || !a.acquireLogReader(w) {
		return
	}
	defer a.releaseLogReader()
	member := r.URL.Query().Get("container")
	page, err := source.ServiceLogSnapshot(r.Context(), id, member, before)
	if err != nil {
		fail(w, 409, "service_unavailable", err.Error())
		return
	}
	reply(w, 200, machineLogSnapshot(page, true))
}

// dockerLogReader is the subset of deploy.Manager read by the machine log
// routes; tests substitute it through Options.dockerLogReader.
type dockerLogReader interface {
	LogSnapshot(ctx context.Context, source string, before ...string) (logs.Snapshot, error)
	ServiceLogSnapshot(ctx context.Context, id, member string, before ...string) (logs.Snapshot, error)
	ExternalLogs(ctx context.Context, id string, before ...string) (logs.Snapshot, error)
}

func (a *API) dockerLogs() dockerLogReader {
	if a.options.dockerLogReader != nil {
		return a.options.dockerLogReader
	}
	if a.options.Installation != nil {
		return a.options.Installation
	}
	return nil
}

func pageQuery(w http.ResponseWriter, r *http.Request) ([]string, error) {
	before, err := logs.PageQuery(r.URL.Query())
	if err != nil {
		fail(w, 400, "invalid_log_cursor", err.Error())
	}
	return before, err
}

// acquireLogReader shares the web's four concurrent reads (logaccess.Readers)
// for every machine log route, paged or not.
func (a *API) acquireLogReader(w http.ResponseWriter) bool {
	select {
	case a.readers <- struct{}{}:
		return true
	default:
		fail(w, 429, "logs_busy", logaccess.ErrBusy.Error())
		return false
	}
}

func (a *API) releaseLogReader() {
	<-a.readers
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
		http.ServeContent(w, r, "jeehost-logs.zip", time.Time{}, f)
	}
}

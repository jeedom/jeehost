package integration

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/jeedom/jeego/internal/lock"
	"github.com/jeedom/jeego/internal/update"
)

// SelfUpdater is shared with the Jeego web UI so checks and installations use
// the same release selection, signed assets and detached worker.
type SelfUpdater interface {
	Status() update.WebStatus
	Check(context.Context, update.Channel) error
	Start(context.Context, string, update.Channel) (update.WorkerRequest, error)
}

func (a *API) updateStatus(w http.ResponseWriter, _ *http.Request) {
	snapshot := a.options.Snapshot()
	if a.options.Updates == nil {
		fail(w, 503, "update_unavailable", "La mise à jour de Jeego est indisponible.")
		return
	}
	status := a.options.Updates.Status()
	if snapshot.Observation {
		status.Enabled = false
		status.Reason = "Jeego est en observation seule."
	}
	reply(w, 200, map[string]any{
		"version": snapshot.Version, "latest": status.Result.Latest,
		"enabled": status.Enabled, "state": status.State, "reason": status.Reason,
		"error": status.Error, "worker": status.Worker,
	})
}

func (a *API) checkUpdate(w http.ResponseWriter, r *http.Request) {
	var request struct{}
	if !body(w, r, &request) || !a.updateAllowed(w) {
		return
	}
	if err := a.options.Updates.Check(a.options.Context, ""); err != nil {
		updateError(w, err)
		return
	}
	reply(w, 202, map[string]string{"state": "checking"})
}

func (a *API) startUpdate(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Version string `json:"version"`
	}
	if !body(w, r, &request) {
		return
	}
	if request.Version == "" {
		fail(w, 400, "invalid_request", "La version de Jeego est requise.")
		return
	}
	if !a.updateAllowed(w) {
		return
	}
	ctx, cancel := context.WithTimeout(a.options.Context, 6*time.Second)
	defer cancel()
	worker, err := a.options.Updates.Start(ctx, request.Version, "")
	if err != nil {
		updateError(w, err)
		return
	}
	w.Header().Set("Location", "/api/v1/update/status")
	reply(w, 202, worker)
}

func (a *API) updateAllowed(w http.ResponseWriter) bool {
	if a.options.Updates == nil {
		fail(w, 503, "update_unavailable", "La mise à jour de Jeego est indisponible.")
		return false
	}
	if a.options.Snapshot().Observation {
		fail(w, 409, "observation_only", "Jeego est en observation seule.")
		return false
	}
	status := a.options.Updates.Status()
	if !status.Enabled {
		fail(w, 409, "operation_unavailable", status.Reason)
		return false
	}
	if status.Worker != nil && (status.Worker.Status == "starting" || status.Worker.Status == "running") {
		updateError(w, lock.ErrBusy)
		return false
	}
	return true
}

func updateError(w http.ResponseWriter, err error) {
	code := "operation_conflict"
	if errors.Is(err, lock.ErrBusy) {
		code = "busy"
	}
	fail(w, 409, code, err.Error())
}

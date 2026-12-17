package web

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/jeedom/jeehost/internal/lock"
	"github.com/jeedom/jeehost/internal/logaccess"
)

func (a *API) downloadLogs(w http.ResponseWriter, r *http.Request) {
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(2 * time.Minute))
	f, err := a.options.Logs.Export(r.Context())
	switch {
	case errors.Is(err, logaccess.ErrBusy):
		fail(w, 429, "un export des journaux est déjà en cours ; réessayez dans un instant")
	case errors.Is(err, lock.ErrBusy):
		fail(w, 409, "une opération est en cours ; réessayez après sa fin")
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		fail(w, 504, "export trop long ou interrompu ; réessayez")
	case err != nil:
		fail(w, 503, "création de l’archive impossible")
	default:
		defer f.Close()
		w.Header().Set("Content-Type", "application/zip")
		name := "jeehost-logs-" + time.Now().UTC().Format("20060102-150405") + ".zip"
		w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
		http.ServeContent(w, r, name, time.Time{}, f)
	}
}

package web

import (
	"context"
	"errors"
	"net/http"
	"os"
	"time"

	"github.com/jeedom/jeego/internal/lock"
	"github.com/jeedom/jeego/internal/logs"
)

func (a *API) downloadLogs(w http.ResponseWriter, r *http.Request) {
	select {
	case a.logExports <- struct{}{}:
		defer func() { <-a.logExports }()
	default:
		fail(w, 429, "un export des journaux est déjà en cours ; réessayez dans un instant")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	// Only sanitized content reaches this private temporary file, always removed
	// after success, cancellation or error. No raw-log staging or retained export.
	f, err := os.CreateTemp("", "jeego-logs-*.zip")
	if err != nil {
		fail(w, 503, "impossible de préparer l’archive des journaux")
		return
	}
	defer os.Remove(f.Name())
	defer f.Close()
	archive := logs.NewArchive(f)
	for _, source := range []string{"jeego", "network", "system", "kernel", "docker"} {
		name := "hote/" + source + ".log"
		if a.options.Host == nil {
			archive.Missing(name)
			continue
		}
		s, err := a.options.Host.ExportLogs(ctx, source)
		if err != nil {
			archive.Missing(name)
			continue
		}
		if err = archive.Add(name, s); err != nil {
			fail(w, 503, "création de l’archive impossible")
			return
		}
	}
	if a.options.Installation != nil {
		err = a.options.Installation.ExportLogs(ctx, archive)
		if errors.Is(err, lock.ErrBusy) {
			fail(w, 409, "une opération est en cours ; réessayez après sa fin")
			return
		}
		if err != nil && !errors.Is(err, logs.ErrExportFull) {
			archive.Missing("jeedom-et-services/collecte")
		}
	} else {
		archive.Missing("jeedom-et-services/installation")
	}
	if ctx.Err() != nil {
		fail(w, 504, "export trop long ou interrompu ; réessayez")
		return
	}
	if err = archive.Close(); err != nil {
		fail(w, 503, "création de l’archive impossible")
		return
	}
	if _, err = f.Seek(0, 0); err != nil {
		fail(w, 503, "lecture de l’archive impossible")
		return
	}
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(2 * time.Minute))
	w.Header().Set("Content-Type", "application/zip")
	name := "jeego-logs-" + time.Now().UTC().Format("20060102-150405") + ".zip"
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	http.ServeContent(w, r, name, time.Time{}, f)
}

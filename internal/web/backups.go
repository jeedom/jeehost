package web

import (
	"errors"
	"mime"
	"net/http"
	"os"
	"time"

	"github.com/jeedom/jeehost/internal/deploy"
	"github.com/jeedom/jeehost/internal/lock"
)

func backupFailure(w http.ResponseWriter, err error) {
	code := http.StatusServiceUnavailable
	switch {
	case errors.Is(err, lock.ErrBusy), errors.Is(err, deploy.ErrBackupChanged):
		code = http.StatusConflict
	case errors.Is(err, os.ErrNotExist):
		code = http.StatusNotFound
	case errors.Is(err, deploy.ErrBackupName):
		code = http.StatusBadRequest
	}
	fail(w, code, err.Error())
}

func (a *API) backups(w http.ResponseWriter, r *http.Request) {
	if a.options.Installation == nil {
		fail(w, 503, "Accès aux sauvegardes indisponible")
		return
	}
	items, err := a.options.Installation.Backups(r.Context())
	if err != nil {
		backupFailure(w, err)
		return
	}
	reply(w, 200, map[string]any{"backups": items})
}

func (a *API) downloadBackup(w http.ResponseWriter, r *http.Request) {
	if a.options.Installation == nil {
		fail(w, 503, "Accès aux sauvegardes indisponible")
		return
	}
	archive, err := a.options.Installation.OpenBackup(r.Context(), r.PathValue("name"), r.URL.Query().Get("revision"))
	if err != nil {
		backupFailure(w, err)
		return
	}
	defer archive.Close()
	// The normal response timeout is ten seconds. Large archives on Wi-Fi need
	// longer; this bound also releases the operation lock for stalled clients.
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(2 * time.Hour))
	w.Header().Set("Content-Type", "application/gzip")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": archive.Backup.Name}))
	w.Header().Set("ETag", `W/"`+archive.Backup.Revision+`"`)
	http.ServeContent(w, r, archive.Backup.Name, archive.Backup.ModifiedAt, archive.File)
}

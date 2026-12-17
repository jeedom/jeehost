package integration

import (
	"errors"
	"net/http"
	"regexp"
	"time"

	"github.com/jeedom/jeehost/internal/lock"
)

var storageRevision = regexp.MustCompile(`^[a-f0-9]{64}$`)

func (a *API) managementStorage(w http.ResponseWriter, r *http.Request) {
	if !available(w, a.options.Installation != nil, "Stockage Docker indisponible") {
		return
	}
	// Docker's disk usage scan can take up to one minute.
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(65 * time.Second))
	report, err := a.options.Installation.Storage(r.Context())
	if errors.Is(err, lock.ErrBusy) {
		fail(w, 409, "busy", "Une opération est en cours. Réessayez après sa fin.")
		return
	}
	if err != nil {
		fail(w, 503, "settings_unavailable", "Impossible de mesurer le stockage Docker.")
		return
	}
	reply(w, 200, report)
}

func (a *API) managementCleanImages(w http.ResponseWriter, r *http.Request) {
	if !a.managementWritable(w) {
		return
	}
	var request struct {
		Confirm  bool   `json:"confirm"`
		Revision string `json:"revision"`
	}
	if !body(w, r, &request) {
		return
	}
	if !request.Confirm || !storageRevision.MatchString(request.Revision) {
		fail(w, 400, "invalid_request", "Confirmation et révision du nettoyage requises.")
		return
	}
	a.startTask(w, "images-clean", a.options.Installation.CleanImagesWork(request.Revision))
}

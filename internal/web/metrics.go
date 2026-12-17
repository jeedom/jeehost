package web

import (
	"net/http"

	"github.com/jeedom/jeehost/internal/metrics"
)

func (a *API) metricsHistory(w http.ResponseWriter, r *http.Request) {
	if a.options.Metrics == nil {
		fail(w, 503, "Historique des métriques indisponible")
		return
	}
	target := r.URL.Query().Get("target")
	if len(target) > metrics.MaxTargetBytes {
		fail(w, 400, "Cible invalide")
		return
	}
	history, err := a.options.Metrics.Read(target)
	if err != nil {
		fail(w, 503, "Lecture de l’historique des métriques impossible")
		return
	}
	reply(w, 200, history)
}

package integration

import (
	"net/http"

	"github.com/jeedom/jeehost/internal/metrics"
)

func (a *API) metricsHistory(w http.ResponseWriter, r *http.Request) {
	target := r.URL.Query().Get("target")
	if len(target) > metrics.MaxTargetBytes {
		fail(w, http.StatusBadRequest, "invalid_request", "Cible invalide")
		return
	}
	if a.options.Metrics == nil {
		fail(w, http.StatusServiceUnavailable, "metrics_unavailable", "Historique des métriques indisponible")
		return
	}
	history, err := a.options.Metrics.Read(target)
	if err != nil {
		fail(w, http.StatusServiceUnavailable, "metrics_unavailable", "Lecture de l’historique des métriques impossible")
		return
	}
	reply(w, http.StatusOK, history)
}

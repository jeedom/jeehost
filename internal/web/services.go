package web

import (
	"net/http"
	"slices"

	"github.com/jeedom/jeego/internal/deploy"
)

func (a *API) serviceCatalog(w http.ResponseWriter, r *http.Request) {
	if a.options.Installation == nil {
		fail(w, 409, "catalogue indisponible")
		return
	}
	reply(w, 200, a.options.Installation.Services())
}
func (a *API) serviceAction(w http.ResponseWriter, r *http.Request) {
	if !a.installationAllowed(w) {
		return
	}
	id := r.PathValue("service")
	action := r.PathValue("action")
	var selected deploy.ServiceDefinition
	for _, service := range a.options.Installation.Services() {
		if service.ID == id && service.Error == "" {
			selected = service
			break
		}
	}
	if selected.ID == "" {
		fail(w, 404, "service inconnu")
		return
	}
	if !slices.Contains(selected.Actions, action) {
		fail(w, 400, "action de service inconnue")
		return
	}
	var request *deploy.ServiceRequest
	if !readBodyLimit(w, r, &request, 256<<10) {
		return
	}
	if request == nil {
		fail(w, 400, "objet JSON requis")
		return
	}
	if slices.Contains([]string{"remove", "update", "recreate", "configure", "revert"}, action) && !request.Confirm {
		fail(w, 400, "confirmation de l’interruption du service requise ; données conservées")
		return
	}
	work, err := deploy.PrepareServiceWork(selected, action, *request)
	if err != nil {
		fail(w, 400, err.Error())
		return
	}
	a.startTask(w, id+"-"+action, work)
}
func (a *API) serviceLogs(w http.ResponseWriter, r *http.Request) {
	if a.options.Installation == nil {
		fail(w, 409, "services indisponibles")
		return
	}
	select {
	case a.logReaders <- struct{}{}:
		defer func() { <-a.logReaders }()
	default:
		fail(w, 429, "trop de lectures simultanées")
		return
	}
	id := r.PathValue("service")
	before, ok := logPageQuery(w, r)
	if !ok {
		return
	}
	if id == "mosquitto" {
		if member := r.URL.Query().Get("container"); member != "" && member != "broker" {
			fail(w, 400, "conteneur de service inconnu")
			return
		}
		snapshot, err := a.options.Installation.LogSnapshot(r.Context(), id, before...)
		if err != nil {
			fail(w, 409, err.Error())
			return
		}
		reply(w, 200, snapshot)
		return
	}
	snapshot, err := a.options.Installation.ServiceLogSnapshot(r.Context(), id, r.URL.Query().Get("container"), before...)
	if err != nil {
		fail(w, 409, err.Error())
		return
	}
	reply(w, 200, snapshot)
}

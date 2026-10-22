package web

import "net/http"

func (a *API) storage(w http.ResponseWriter, r *http.Request) {
	if a.options.Installation == nil {
		fail(w, 409, "stockage indisponible")
		return
	}
	result, err := a.options.Installation.Storage(r.Context())
	if err != nil {
		fail(w, 409, err.Error())
		return
	}
	reply(w, 200, result)
}

func (a *API) cleanImages(w http.ResponseWriter, r *http.Request) {
	if !a.installationAllowed(w) {
		return
	}
	var body struct {
		Confirm  bool   `json:"confirm"`
		Revision string `json:"revision"`
	}
	if !readBody(w, r, &body) {
		return
	}
	if !body.Confirm || len(body.Revision) != 64 {
		fail(w, 400, "confirmation du nettoyage et révision de la liste requises")
		return
	}
	a.startTask(w, "images-clean", a.options.Installation.CleanImagesWork(body.Revision))
}

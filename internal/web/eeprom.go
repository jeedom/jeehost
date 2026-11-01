package web

import "net/http"

func (a *API) eepromMaintenance(w http.ResponseWriter, r *http.Request) {
	if !a.hostAllowed(w, true) {
		return
	}
	if a.options.EEPROM == nil || a.options.EEPROM.Snapshot() == nil {
		fail(w, 409, "maintenance EEPROM indisponible sur cette machine")
		return
	}
	action := r.PathValue("action")
	if action != "check" && action != "update" {
		fail(w, 400, "action EEPROM inconnue")
		return
	}
	var body struct {
		Confirm bool `json:"confirm"`
	}
	if !readBody(w, r, &body) {
		return
	}
	if action == "update" && !body.Confirm {
		fail(w, 400, "confirmation de la préparation EEPROM requise")
		return
	}
	a.startTask(w, "eeprom-"+action, a.options.EEPROM.Work(action == "update"))
}

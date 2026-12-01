package web

import (
	"context"
	"net"
	"net/http"
	"time"

	"github.com/jeedom/jeego/internal/lock"
	"github.com/jeedom/jeego/internal/network"
	"github.com/jeedom/jeego/internal/tasks"
)

func (a *API) networkAvailable(w http.ResponseWriter, mutate bool) bool {
	if a.options.Network == nil {
		fail(w, 409, "Gestion réseau indisponible")
		return false
	}
	if mutate && a.options.Snapshot().Observation {
		fail(w, 409, "Observation seule : corrigez la configuration avant une modification réseau")
		return false
	}
	return true
}
func (a *API) networkStatus(w http.ResponseWriter, r *http.Request) {
	if !a.networkAvailable(w, false) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 6*time.Second)
	defer cancel()
	reply(w, 200, a.options.Network.Inspect(ctx))
}

func (a *API) networkInternetCheck(w http.ResponseWriter, r *http.Request) {
	if !a.networkAvailable(w, true) {
		return
	}
	var body struct {
		Enabled *bool `json:"enabled"`
	}
	if !readBody(w, r, &body) {
		return
	}
	if body.Enabled == nil {
		fail(w, 400, "Indiquez si le contrôle Internet doit être activé")
		return
	}
	a.startTask(w, "network-internet-check", func(ctx context.Context, p *tasks.Progress) error {
		if err := a.options.Network.SetInternetCheck(*body.Enabled); err != nil {
			return err
		}
		if *body.Enabled {
			return p.Step("Contrôle Internet activé")
		}
		if a.options.Cellular != nil {
			if err := a.options.Cellular.SuspendInternet(ctx); err != nil {
				return err
			}
		}
		return p.Step("Contrôle Internet désactivé")
	})
}

func (a *API) networkApply(w http.ResponseWriter, r *http.Request) {
	if !a.networkAvailable(w, true) {
		return
	}
	var body network.Request
	if !readBody(w, r, &body) {
		return
	}
	if err := body.Validate(); err != nil {
		fail(w, 400, err.Error())
		return
	}
	if err := a.options.Network.CheckTarget(body); err != nil {
		fail(w, 409, err.Error())
		return
	}
	address := a.options.Snapshot().Config.Web.Address
	if address != "0.0.0.0" && address != "::" {
		fail(w, 409, "L'interface Jeego doit écouter sur 0.0.0.0 ou :: avant un changement d'adresse réseau")
		return
	}
	if a.options.Updates != nil {
		u := a.options.Updates.Status()
		if u.WorkerActive() {
			fail(w, 409, lock.ErrBusy.Error())
			return
		}
	}
	a.startTask(w, "network-change", a.options.Network.Work(body))
}
func localAddress(r *http.Request) (string, bool) {
	addr, ok := r.Context().Value(http.LocalAddrContextKey).(net.Addr)
	if !ok {
		return "", false
	}
	if addr.Network() == "unix" {
		return "", true
	}
	host, _, _ := net.SplitHostPort(addr.String())
	return host, false
}
func (a *API) networkSetup(w http.ResponseWriter, r *http.Request) {
	if !a.networkAvailable(w, true) {
		return
	}
	var empty struct{}
	if !readBody(w, r, &empty) {
		return
	}
	if a.options.Updates != nil {
		u := a.options.Updates.Status()
		if u.WorkerActive() {
			fail(w, 409, lock.ErrBusy.Error())
			return
		}
	}
	address := a.options.Snapshot().Config.Web.Address
	if address != "0.0.0.0" && address != "::" {
		fail(w, 409, "L’interface Jeego doit écouter sur 0.0.0.0 ou :: avant la migration réseau")
		return
	}
	a.startTask(w, "network-manager-install", a.options.Network.InstallNetworkManagerWork())
}
func (a *API) networkSetupCancel(w http.ResponseWriter, r *http.Request) {
	if !a.networkAvailable(w, false) {
		return
	}
	var empty struct{}
	if !readBody(w, r, &empty) {
		return
	}
	a.startTask(w, "network-manager-cancel", a.options.Network.CancelNetworkManagerWork())
}
func (a *API) networkConfirm(w http.ResponseWriter, r *http.Request) {
	if !a.networkAvailable(w, false) {
		return
	}
	var body struct {
		ID string `json:"id"`
	}
	if !readBody(w, r, &body) {
		return
	}
	ip, cli := localAddress(r)
	if err := a.options.Network.Confirm(body.ID, ip, cli); err != nil {
		fail(w, 409, err.Error())
		return
	}
	reply(w, 200, map[string]string{"status": "confirmed"})
}
func (a *API) networkCancel(w http.ResponseWriter, r *http.Request) {
	if !a.networkAvailable(w, false) {
		return
	}
	var body struct {
		ID string `json:"id"`
	}
	if !readBody(w, r, &body) {
		return
	}
	if err := a.options.Network.Cancel(body.ID); err != nil {
		fail(w, 409, err.Error())
		return
	}
	reply(w, 202, map[string]string{"status": "rollback"})
}
func (a *API) wifiScan(w http.ResponseWriter, r *http.Request) {
	if !a.networkAvailable(w, true) {
		return
	}
	var body struct {
		Interface string `json:"interface"`
	}
	if !readBody(w, r, &body) {
		return
	}
	if err := a.options.Network.CheckTarget(network.Request{Interface: body.Interface, Action: "scan"}); err != nil {
		fail(w, 409, err.Error())
		return
	}
	// Scan is asynchronous under the common lock. Results are kept in memory only.
	a.startTask(w, "network-scan", a.options.Network.ScanWork(body.Interface))
}

func (a *API) hotspotInstall(w http.ResponseWriter, r *http.Request) {
	if !a.networkAvailable(w, true) {
		return
	}
	var empty struct{}
	if !readBody(w, r, &empty) {
		return
	}
	a.startTask(w, "network-hotspot-install", a.options.Network.InstallHotspotWork())
}

func (a *API) hotspotPassword(w http.ResponseWriter, r *http.Request) {
	if !a.networkAvailable(w, false) {
		return
	}
	var body struct {
		Profile string `json:"profile"`
	}
	if !readBody(w, r, &body) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 6*time.Second)
	defer cancel()
	password, err := a.options.Network.HotspotPassword(ctx, body.Profile)
	if err != nil {
		fail(w, 409, err.Error())
		return
	}
	reply(w, 200, map[string]string{"password": password})
}

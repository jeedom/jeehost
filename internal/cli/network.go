package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jeedom/jeego/internal/cellular"
	"github.com/jeedom/jeego/internal/network"
)

func networkCommand(ctx context.Context, args []string, out, stderr io.Writer) error {
	if len(args) < 2 {
		return errors.New("usage : jeego network status|set|confirm|cancel ; jeego wifi status|scan|connect|disconnect")
	}
	scope, action := args[0], args[1]
	f, p := flags(scope+" "+action, stderr)
	var r network.Request
	var mobile cellular.Request
	f.StringVar(&mobile.Modem, "modem", "", "chemin du modem fourni par cellular status")
	f.StringVar(&mobile.Primary, "primary", "", "obsolète : Ethernet puis Wi-Fi sont sélectionnés automatiquement")
	f.StringVar(&mobile.APN, "apn", "", "APN opérateur")
	f.StringVar(&mobile.Username, "username", "", "identifiant opérateur")
	pinFile := f.String("pin-file", "", "fichier privé contenant le PIN SIM")
	f.StringVar(&r.Interface, "interface", "", "interface réseau à modifier")
	f.StringVar(&r.Mode, "mode", "", "dhcp ou static")
	f.StringVar(&r.Address, "address", "", "adresse IPv4 en CIDR")
	f.StringVar(&r.Mask, "mask", "", "masque IPv4 alternatif au CIDR")
	f.StringVar(&r.Gateway, "gateway", "", "passerelle IPv4")
	dns := f.String("dns", "", "DNS séparés par une virgule")
	f.StringVar(&r.SSID, "ssid", "", "nom du réseau Wi-Fi")
	f.StringVar(&r.Security, "security", "", "wpa-psk, sae ou open")
	secret := f.String("password-file", "", "fichier root 0600 contenant la clé Wi-Fi (jamais en argument)")
	id := f.String("id", "", "identifiant du changement à confirmer ou annuler")
	if err := f.Parse(args[2:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if f.NArg() != 0 {
		return errors.New("arguments inattendus")
	}
	path := "/api/v1/network/"
	method := http.MethodPost
	var body any
	switch {
	case scope == "network" && (action == "install-manager" || action == "cancel-setup"):
		if action == "install-manager" {
			path += "setup"
		} else {
			path += "setup/cancel"
		}
		body = struct{}{}
	case scope == "cellular" && action == "status":
		path = "/api/v1/cellular/status"
		method = http.MethodGet
	case scope == "cellular" && (action == "install" || action == "disable" || action == "power"):
		path = "/api/v1/cellular/" + action
		body = struct{}{}
	case scope == "cellular" && action == "configure":
		var err error
		if *pinFile != "" {
			mobile.PIN, err = readCellularSecret(*pinFile)
			if err != nil {
				return err
			}
		}
		if *secret != "" {
			mobile.Password, err = readCellularSecret(*secret)
			if err != nil {
				return err
			}
		}
		if err := mobile.Validate(); err != nil {
			return err
		}
		path = "/api/v1/cellular/configure"
		body = mobile
	case action == "status":
		if scope != "network" && scope != "wifi" {
			return errors.New("commande inconnue")
		}
		path += "status"
		method = http.MethodGet
	case scope == "network" && (action == "confirm" || action == "cancel"):
		if *id == "" {
			return errors.New("--id requis")
		}
		path += action
		body = map[string]string{"id": *id}
	case scope == "network" && action == "set":
		if *dns != "" {
			for _, v := range strings.Split(*dns, ",") {
				r.DNS = append(r.DNS, strings.TrimSpace(v))
			}
		}
		if *secret != "" || *id != "" {
			return errors.New("option non applicable à network set")
		}
		if err := r.Validate(); err != nil {
			return err
		}
		path += "apply"
		body = r
	case scope == "wifi" && action == "scan":
		if r.Interface == "" {
			return errors.New("--interface requis")
		}
		path = "/api/v1/wifi/scan"
		body = map[string]string{"interface": r.Interface}
	case scope == "wifi" && (action == "connect" || action == "disconnect"):
		r.Action = action
		if *secret != "" {
			info, err := os.Lstat(*secret)
			if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() > 256 {
				return errors.New("fichier de clé régulier, privé (0600) et limité à 256 octets requis")
			}
			b, err := os.ReadFile(*secret)
			if err != nil {
				return errors.New("lecture de la clé Wi-Fi impossible")
			}
			r.Password = strings.TrimSuffix(strings.TrimSuffix(string(b), "\n"), "\r")
		}
		if err := r.Validate(); err != nil {
			return err
		}
		path += "apply"
		body = r
	default:
		return errors.New("commande réseau inconnue")
	}
	tr := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", filepath.Join(p.RuntimeDir, "control.sock"))
	}}
	defer tr.CloseIdleConnections()
	client := &http.Client{Transport: tr, Timeout: 10 * time.Second}
	token := ""
	if method == http.MethodPost {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://localhost/api/v1/session", nil)
		res, err := client.Do(req)
		if err != nil {
			return errors.New("service Jeego inaccessible ; démarrez-le pour conserver le retour réseau indépendant de la CLI")
		}
		var session struct {
			Token string `json:"csrf_token"`
		}
		err = json.NewDecoder(res.Body).Decode(&session)
		res.Body.Close()
		if err != nil {
			return err
		}
		token = session.Token
	}
	data, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, _ := http.NewRequestWithContext(ctx, method, "http://localhost"+path, bytes.NewReader(data))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Jeego-CSRF", token)
	res, err := client.Do(req)
	if err != nil {
		return errors.New("service Jeego inaccessible ; vérifiez le service et vos droits root")
	}
	defer res.Body.Close()
	if res.StatusCode >= 400 {
		var e struct {
			Error string `json:"error"`
		}
		_ = json.NewDecoder(res.Body).Decode(&e)
		return errors.New(e.Error)
	}
	if scope == "wifi" && action == "status" {
		var report network.Report
		if err = json.NewDecoder(res.Body).Decode(&report); err != nil {
			return err
		}
		wireless := make([]network.Interface, 0)
		for _, i := range report.Interfaces {
			if i.Wireless {
				wireless = append(wireless, i)
			}
		}
		if len(wireless) == 0 {
			return errors.New("aucune interface Wi-Fi prise en charge détectée sur l'hôte")
		}
		report.Interfaces = wireless
		return json.NewEncoder(out).Encode(report)
	}
	if _, err = io.Copy(out, io.LimitReader(res.Body, 1<<20)); err != nil {
		return err
	}
	if method == http.MethodPost {
		if scope == "cellular" {
			fmt.Fprintln(out, "Demande 4G acceptée ; consultez jeego cellular status et les événements.")
			return nil
		}
		switch action {
		case "install-manager", "cancel-setup":
			fmt.Fprintln(out, "Préparation réseau demandée ; consultez setup dans jeego network status pour le besoin de redémarrage et le résultat.")
		case "confirm":
			fmt.Fprintln(out, "Configuration réseau confirmée.")
		case "cancel":
			fmt.Fprintln(out, "Retour aux réglages précédents demandé.")
		case "scan":
			fmt.Fprintln(out, "Recherche lancée ; consultez scans dans jeego network status.")
		default:
			fmt.Fprintln(out, "Demande acceptée. Consultez jeego network status et l'historique. Après application, confirmez avec jeego network confirm --id IDENTIFIANT sous 120 secondes ; sinon l'ancien réseau est rétabli.")
		}
	}
	return nil
}

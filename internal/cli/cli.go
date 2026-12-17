package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/jeedom/jeehost/internal/app"
	"github.com/jeedom/jeehost/internal/auth"
	"github.com/jeedom/jeehost/internal/buildinfo"
	"github.com/jeedom/jeehost/internal/config"
	"github.com/jeedom/jeehost/internal/deploy"
	"github.com/jeedom/jeehost/internal/logs"
	"github.com/jeedom/jeehost/internal/service"
	"github.com/jeedom/jeehost/internal/tasks"
	"github.com/jeedom/jeehost/internal/update"
	"github.com/jeedom/jeehost/internal/webtls"
)

const Help = `Jeehost — gestionnaire Jeedom sous Docker (Linux amd64/arm64)

Usage :
  jeehost --help
  jeehost --version
  jeehost install service [--address 0.0.0.0] [--port 81]
  jeehost install full [--image ` + deploy.DefaultImage + `] [--timezone Europe/Paris]
  jeehost run [--config CHEMIN] [--state-dir CHEMIN] [--runtime-dir CHEMIN]
  jeehost status [--runtime-dir CHEMIN]
  jeehost tls info [--config CHEMIN] [--state-dir CHEMIN]
  jeehost start | stop | restart | retry
  jeehost mode auto|manual|maintenance|resume
  jeehost docker start
  jeehost api enable|rotate --yes
  jeehost image check
  jeehost image update [--force] [--strategy direct|backup|restore] --yes
  jeehost reset --confirm RESET | --resume
  jeehost network status
  jeehost network install-manager|cancel-setup
  jeehost network set --interface eth0 --mode dhcp
  jeehost network set --interface eth0 --mode static --address 192.168.1.10/24 --gateway 192.168.1.1 --dns 192.168.1.1
  jeehost network confirm|cancel --id IDENTIFIANT
  jeehost wifi status|scan --interface wlan0
  jeehost wifi connect --interface wlan0 --ssid NOM --password-file CHEMIN
  jeehost wifi disconnect --interface wlan0
  jeehost cellular status|install|disable|power
  jeehost cellular configure --modem CHEMIN [--apn APN] [--pin-file CHEMIN]
  jeehost host check
  jeehost host update --yes
  jeehost update [--check] [--channel stable|beta] [--token-file CHEMIN]

Le canal est mémorisé et partagé avec l'interface web ; stable par défaut.
Le canal beta inclut les préversions publiées. Aucun downgrade automatique.

0.7.x : téléchargement des sauvegardes locales depuis le web ; version du Core dans status.
Configuration IP de l’hôte et Wi-Fi avec retour automatique.
Image update : sauvegarde Jeedom par défaut ; restore réinitialise puis restaure.
host update peut interrompre Docker/Jeedom ; aucun reboot automatique.
Reset : effacement définitif HTML/SQL et sauvegardes locales, sans sauvegarde automatique.
Installation du service réservée à Debian 11/12/13 avec systemd et root.
Interface HTTPS avec authentification PAM root et session de 24 h.
HTTPS : port 81 par défaut ; aucune écoute HTTP.
Les chemins personnalisés sont destinés au développement et doivent rester
identiques pour toutes les commandes d'une même installation.
`

func flags(name string, stderr io.Writer) (*flag.FlagSet, *app.Paths) {
	f := flag.NewFlagSet(name, flag.ContinueOnError)
	f.SetOutput(stderr)
	p := app.DefaultPaths()
	f.StringVar(&p.Config, "config", p.Config, "fichier de configuration")
	f.StringVar(&p.StateDir, "state-dir", p.StateDir, "répertoire de l'état persistant")
	f.StringVar(&p.RuntimeDir, "runtime-dir", p.RuntimeDir, "répertoire des verrous et du socket local")
	return f, &p
}

func Run(ctx context.Context, args []string, out, stderr io.Writer) error {
	if len(args) == 0 {
		fmt.Fprint(out, Help)
		return nil
	}
	switch args[0] {
	case "_luna-button":
		return lunaButton(ctx, args[1:])
	case "_pam":
		if len(args) != 1 {
			return errors.New("arguments inattendus")
		}
		return auth.RunPAM(os.Stdin, out)
	case "tls":
		if len(args) < 2 || args[1] != "info" {
			return errors.New("usage : jeehost tls info")
		}
		f, p := flags("tls info", stderr)
		if err := f.Parse(args[2:]); err != nil {
			return err
		}
		if f.NArg() != 0 {
			return errors.New("arguments inattendus")
		}
		c := config.Load(p.Config).Config
		info, err := webtls.ReadInfo(filepath.Join(p.StateDir, "tls"), c.TLS.Certificate)
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "HTTPS : %s\nEmpreinte SHA-256 serveur : %s\nEmpreinte SHA-256 certificat à importer : %s\nCertificat personnel : %t\n", c.HTTPSAddress(), info.ServerFingerprint, info.Fingerprint, info.Custom)
		return nil
	case "api":
		return apiCommand(ctx, args, out, stderr)
	case "network", "wifi", "cellular":
		return networkCommand(ctx, args, out, stderr)
	case "reset":
		return reset(ctx, args[1:], out, stderr)
	case "image", "host":
		return maintenance(ctx, args, out, stderr)
	case "--help", "-h", "help":
		fmt.Fprint(out, Help)
		return nil
	case "--version", "version":
		fmt.Fprintf(out, "jeehost %s (%s, %s)\n", buildinfo.Version, buildinfo.Commit, buildinfo.Date)
		return nil
	case "_update-worker":
		f := flag.NewFlagSet("_update-worker", flag.ContinueOnError)
		f.SetOutput(stderr)
		id := f.String("request-id", "", "demande interne")
		version := f.String("expected-version", "", "version validée dans le web")
		if err := f.Parse(args[1:]); err != nil {
			return err
		}
		if f.NArg() != 0 {
			return errors.New("arguments inattendus")
		}
		if err := service.CheckInstall(); err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
		defer cancel()
		return update.RunWorker(ctx, *id, *version)
	case "update":
		f := flag.NewFlagSet("update", flag.ContinueOnError)
		f.SetOutput(stderr)
		check := f.Bool("check", false, "vérifier la dernière release sans installer de binaire")
		channelName := f.String("channel", "", "canal mémorisé : stable ou beta (inclut les préversions)")
		stateDir := f.String("state-dir", config.DefaultStateDir, "répertoire de l'état persistant")
		runtimeDir := f.String("runtime-dir", config.DefaultRuntimeDir, "répertoire des verrous")
		tokenPath := f.String("token-file", update.TokenPath, "fichier privé contenant un token GitHub Contents en lecture")
		if err := f.Parse(args[1:]); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil
			}
			return err
		}
		if f.NArg() != 0 {
			return errors.New("arguments inattendus")
		}
		if err := update.Channel(*channelName).Validate(); err != nil {
			return err
		}
		if !*check {
			if err := service.CheckInstall(); err != nil {
				return err
			}
		}
		if _, err := os.Stat("/etc/systemd/system/jeehost.service"); err != nil && !*check {
			return errors.New("installez d'abord le service avec jeehost install service")
		}
		channel, err := selectUpdateChannel(*stateDir, *runtimeDir, *channelName)
		if err != nil {
			return err
		}
		token, err := update.ReadToken(*tokenPath)
		if err != nil {
			return err
		}
		u := update.Default(token, channel)
		u.StateDir, u.RuntimeDir = *stateDir, *runtimeDir
		if *check {
			if _, err := os.Stat(update.BinaryPath); errors.Is(err, os.ErrNotExist) {
				u.Target, err = os.Executable()
				if err != nil {
					return err
				}
			}
		}
		ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
		defer cancel()
		var result update.Result
		if *check {
			result, err = u.Check(ctx)
		} else {
			result, err = u.Run(ctx)
		}
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "Canal : %s\nVersion installée : %s\nDernière release : %s\n", channel, result.Current, result.Latest)
		if result.Updated {
			fmt.Fprintln(out, "Mise à jour Jeehost terminée.")
		} else if result.Restarted {
			fmt.Fprintln(out, "Binaire à jour ; service redémarré.")
		} else if *check {
			if result.Available {
				fmt.Fprintln(out, "Mise à jour disponible ; lancez sudo jeehost update pour l'installer.")
			} else {
				fmt.Fprintln(out, "Jeehost est déjà à jour (aucun downgrade).")
			}
		} else {
			fmt.Fprintln(out, "Jeehost est déjà à jour (aucun downgrade).")
		}
		return nil
	case "run", "status":
		f, p := flags(args[0], stderr)
		if err := f.Parse(args[1:]); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil
			}
			return err
		}
		if f.NArg() != 0 {
			return errors.New("arguments inattendus")
		}
		switch args[0] {
		case "run":
			journal, err := service.OpenJournalPolicy(p.StateDir)
			logger := logs.NewLogger(stderr, os.Getenv("JOURNAL_STREAM") != "", journal)
			slog.SetDefault(logger)
			if err != nil {
				logger.Error("Réglages de conservation illisibles, niveau Notifications importantes appliqué", "error", err)
			}
			return app.Run(ctx, *p, logger, journal)
		case "status":
			return status(ctx, p.RuntimeDir, out)
		}
	case "start", "stop", "restart", "retry", "mode", "docker":
		action, mode, remaining := args[0], "", args[1:]
		if action == "mode" {
			if len(remaining) == 0 {
				return errors.New("usage : jeehost mode auto|manual|maintenance|resume")
			}
			mode, remaining = remaining[0], remaining[1:]
		}
		if action == "docker" {
			if len(remaining) == 0 || remaining[0] != "start" {
				return errors.New("usage : jeehost docker start")
			}
			action, remaining = "docker-start", remaining[1:]
		}
		if err := deploy.ValidateAction(action, mode); err != nil {
			return err
		}
		f, p := flags(args[0], stderr)
		if err := f.Parse(remaining); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil
			}
			return err
		}
		if f.NArg() != 0 {
			return errors.New("arguments inattendus")
		}
		manager, _, err := newCLIManager(p, nil, false)
		if err != nil {
			return err
		}
		t, err := manager.Action(ctx, action, mode)
		if t.ID != "" {
			_ = json.NewEncoder(out).Encode(t)
		}
		return err
	case "install":
		if len(args) < 2 {
			return errors.New("usage : jeehost install service|full")
		}
		if args[1] != "service" && args[1] != "full" {
			return errors.New("usage : jeehost install service|full")
		}
		f := flag.NewFlagSet("install "+args[1], flag.ContinueOnError)
		f.SetOutput(stderr)
		c := config.Default()
		var requested *deploy.Settings
		if args[1] == "full" {
			settings, e := deploy.LoadSettings(deploy.SettingsPath)
			if e != nil {
				return e
			}
			requested = &settings
			f.StringVar(&requested.Image, "image", settings.Image, "image Jeedom avec tag ou digest explicite")
			f.StringVar(&requested.Timezone, "timezone", settings.Timezone, "fuseau IANA du conteneur")
		}
		f.StringVar(&c.Web.Address, "address", c.Web.Address, "adresse IP d'écoute initiale")
		f.IntVar(&c.Web.Port, "port", c.Web.Port, "port initial de l'interface")
		if err := f.Parse(args[2:]); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil
			}
			return err
		}
		if f.NArg() != 0 {
			return errors.New("arguments inattendus")
		}
		if err := service.CheckInstall(); err != nil {
			return err
		}
		if c.Web.Port == c.API.Port {
			c.API.Port++
		}
		if requested != nil {
			if err := requested.Validate(); err != nil {
				return err
			}
			if c.Web.Port == 80 {
				return errors.New("les ports de Jeehost et Jeedom doivent être distincts")
			}
		}
		if warning := auth.RootAccessWarning("/etc/shadow"); warning != "" {
			fmt.Fprintln(stderr, warning)
		}
		installer := service.DefaultInstaller()
		installer.ReuseRunning = args[1] == "full"
		if _, err := installer.Install(ctx, c); err != nil {
			return err
		}
		active, err := config.Read(config.DefaultPath)
		if err != nil {
			return err
		}
		if requested != nil {
			manager := deploy.New(tasks.New(config.DefaultStateDir, config.DefaultRuntimeDir), "")
			manager.Tasks.OnStep = func(message string) { fmt.Fprintln(stderr, message) }
			t, e := manager.Run(ctx, requested)
			if t.ID != "" {
				_ = json.NewEncoder(out).Encode(t)
			}
			if e != nil {
				return e
			}
			if manager.Observe(ctx).Health == "healthy" {
				fmt.Fprintln(out, "Installation complète terminée ; Jeedom est disponible sur le port 80.")
			} else {
				fmt.Fprintln(out, "Installation vérifiée ; mode et état souhaité conservés.")
			}
		}
		fmt.Fprintf(out, "Service Jeehost installé, activé au démarrage et actif.\nInterface : https://%s (remplacez l'adresse générique par l'IP de la machine).\nConnexion : root et son mot de passe, distinct de celui de votre utilisateur sudo.\nLa configuration existante est conservée.\n", active.Address())
		if warning := auth.RootAccessWarning("/etc/shadow"); warning != "" {
			fmt.Fprintln(stderr, warning)
		}
		return nil
	default:
		return fmt.Errorf("commande inconnue %q ; consultez jeehost --help", args[0])
	}
	return nil
}

// newCLIManager applique le préambule commun des commandes Jeedom : contrôle
// de l'installation pour les chemins standard, refus d'une configuration en
// observation seule et réglages Jeedom à côté d'une configuration personnalisée.
// steps reçoit la progression des tâches ; recover reprend les tâches
// interrompues avant de lancer la commande.
func newCLIManager(p *app.Paths, steps io.Writer, recover bool) (*deploy.Manager, config.Loaded, error) {
	if *p == app.DefaultPaths() {
		if err := service.CheckInstall(); err != nil {
			return nil, config.Loaded{}, err
		}
	}
	loaded := config.Load(p.Config)
	if loaded.Observation {
		return nil, loaded, errors.New("configuration invalide : observation seule")
	}
	m := deploy.New(tasks.New(p.StateDir, p.RuntimeDir), "")
	if *p != app.DefaultPaths() {
		m.SettingsPath = filepath.Join(filepath.Dir(p.Config), "jeedom.json")
	}
	if steps != nil {
		m.Tasks.OnStep = func(s string) { fmt.Fprintln(steps, s) }
	}
	if recover {
		if err := m.Tasks.Recover(); err != nil {
			return nil, loaded, err
		}
	}
	return m, loaded, nil
}

func selectUpdateChannel(stateDir, runtimeDir, name string) (update.Channel, error) {
	if name == "" {
		return update.ReadChannel(stateDir)
	}
	channel := update.Channel(name)
	if err := update.SaveChannel(stateDir, runtimeDir, channel); err != nil {
		return "", err
	}
	return channel, nil
}

func status(ctx context.Context, runtimeDir string, out io.Writer) error {
	client := service.ControlClient(runtimeDir, 5*time.Second)
	defer client.CloseIdleConnections()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://localhost/api/v1/status", nil)
	r, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("service Jeehost inaccessible ; vérifiez son état, vos droits et le répertoire runtime : %w", err)
	}
	defer r.Body.Close()
	if r.StatusCode != 200 {
		return fmt.Errorf("statut HTTP %d", r.StatusCode)
	}
	_, err = io.Copy(out, io.LimitReader(r.Body, 1<<20))
	return err
}

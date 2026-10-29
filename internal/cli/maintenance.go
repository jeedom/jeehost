package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"path/filepath"

	"github.com/jeedom/jeego/internal/app"
	"github.com/jeedom/jeego/internal/config"
	"github.com/jeedom/jeego/internal/deploy"
	"github.com/jeedom/jeego/internal/service"
	"github.com/jeedom/jeego/internal/tasks"
)

func maintenance(ctx context.Context, args []string, out, stderr io.Writer) error {
	if len(args) < 2 || (args[1] != "check" && args[1] != "update") {
		return errors.New("usage : jeego image|host check|update [--yes] [--force pour l'image]")
	}
	f, p := flags(args[0]+" "+args[1], stderr)
	yes := f.Bool("yes", false, "confirmer l’opération et l’interruption possible")
	force := f.Bool("force", false, "recréer même si le digest d'image est inchangé")
	strategy := f.String("strategy", "backup", "changement d’image : direct, backup (défaut) ou restore (réinitialisation puis restauration)")
	if err := f.Parse(args[2:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if f.NArg() != 0 {
		return errors.New("arguments inattendus")
	}
	if *force && (args[0] != "image" || args[1] != "update") {
		return errors.New("--force est réservé à image update")
	}
	if args[1] == "update" && !*yes {
		return errors.New("confirmez avec --yes : interruption possible de Docker/Jeedom ; sauvegarde Jeedom par défaut pour l’image, aucun rollback SQL ou APT garanti")
	}
	if *p == app.DefaultPaths() {
		if err := service.CheckInstall(); err != nil {
			return err
		}
	}
	if config.Load(p.Config).Observation {
		return errors.New("configuration invalide : observation seule")
	}
	m := deploy.New(tasks.New(p.StateDir, p.RuntimeDir), "")
	if *p != app.DefaultPaths() {
		m.SettingsPath = filepath.Join(filepath.Dir(p.Config), "jeedom.json")
	}
	m.Tasks.OnStep = func(s string) { fmt.Fprintln(stderr, s) }
	if err := m.Tasks.Recover(); err != nil {
		return err
	}
	work := m.ImageCheckWork()
	if args[0] == "host" {
		work = m.HostWork(args[1] == "update")
	} else if args[1] == "update" {
		request := deploy.ImageTransitionRequest{Confirm: *yes, Force: *force, Strategy: *strategy}
		if state, err := deploy.LoadState(m.StatePath); err == nil {
			request.InstanceID = state.ID
		}
		if err := request.Validate(); err != nil {
			return err
		}
		work = m.ImageTransitionWork(request)
	}
	t, err := m.Tasks.Run(ctx, args[0]+"-"+args[1], work)
	if t.ID != "" {
		_ = json.NewEncoder(out).Encode(t)
	}
	if args[1] == "check" {
		if args[0] == "image" {
			_ = json.NewEncoder(out).Encode(m.ImageStatus())
		} else {
			_ = json.NewEncoder(out).Encode(m.HostStatus())
		}
	}
	return err
}

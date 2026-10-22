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

func apiCommand(ctx context.Context, args []string, out, stderr io.Writer) error {
	if len(args) < 2 || (args[1] != "enable" && args[1] != "rotate") {
		return errors.New("usage : jeego api enable|rotate --yes")
	}
	f, p := flags("api "+args[1], stderr)
	yes := f.Bool("yes", false, "confirmer la recréation de Jeedom sur la même image avec conservation des données")
	if err := f.Parse(args[2:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if f.NArg() != 0 {
		return errors.New("arguments inattendus")
	}
	if !*yes {
		return errors.New("confirmez avec --yes : Jeedom sera recréé sur la même image locale pour injecter la clé API ; données conservées")
	}
	if *p == app.DefaultPaths() {
		if err := service.CheckInstall(); err != nil {
			return err
		}
	}
	loaded := config.Load(p.Config)
	if loaded.Observation {
		return errors.New("configuration invalide : observation seule")
	}
	m := deploy.New(tasks.New(p.StateDir, p.RuntimeDir), "")
	m.APIURL = loaded.Config.APIURL()
	m.SettingsPath = filepath.Join(filepath.Dir(p.Config), "jeedom.json")
	m.Tasks.OnStep = func(s string) { fmt.Fprintln(stderr, s) }
	if err := m.Tasks.Recover(); err != nil {
		return err
	}
	t, err := m.Tasks.Run(ctx, "api-"+args[1], m.RecreateAPIWork(args[1] == "rotate"))
	if t.ID != "" {
		_ = json.NewEncoder(out).Encode(t)
	}
	return err
}

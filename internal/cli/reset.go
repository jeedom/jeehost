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

func reset(ctx context.Context, args []string, out, stderr io.Writer) error {
	f, paths := flags("reset", stderr)
	confirm := f.String("confirm", "", "RESET : effacer fichiers, plugins, sauvegardes locales et SQL sans sauvegarde automatique")
	resume := f.Bool("resume", false, "reprendre uniquement le reset confirmé enregistré")
	if err := f.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if f.NArg() != 0 {
		return errors.New("usage : jeego reset --confirm RESET | --resume")
	}
	request := deploy.ResetRequest{Confirm: *confirm, Resume: *resume}
	if err := request.Validate(); err != nil {
		return err
	}
	if *paths == app.DefaultPaths() {
		if err := service.CheckInstall(); err != nil {
			return err
		}
	}
	if config.Load(paths.Config).Observation {
		return errors.New("configuration invalide : observation seule")
	}
	m := deploy.New(tasks.New(paths.StateDir, paths.RuntimeDir), "")
	if *paths != app.DefaultPaths() {
		m.SettingsPath = filepath.Join(filepath.Dir(paths.Config), "jeedom.json")
	}
	m.Tasks.OnStep = func(s string) { fmt.Fprintln(stderr, s) }
	t, err := m.ResetRun(ctx, request)
	if t.ID != "" {
		_ = json.NewEncoder(out).Encode(t)
	}
	return err
}

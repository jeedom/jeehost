package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"

	"github.com/jeedom/jeehost/internal/deploy"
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
		return errors.New("usage : jeehost reset --confirm RESET | --resume")
	}
	request := deploy.ResetRequest{Confirm: *confirm, Resume: *resume}
	if err := request.Validate(); err != nil {
		return err
	}
	m, _, err := newCLIManager(paths, stderr, false)
	if err != nil {
		return err
	}
	t, err := m.ResetRun(ctx, request)
	if t.ID != "" {
		_ = json.NewEncoder(out).Encode(t)
	}
	return err
}

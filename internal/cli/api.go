package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"
)

func apiCommand(ctx context.Context, args []string, out, stderr io.Writer) error {
	if len(args) < 2 || (args[1] != "enable" && args[1] != "rotate") {
		return errors.New("usage : jeehost api enable|rotate --yes")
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
	// Avec les chemins standard, SettingsPath vaut déjà /etc/jeehost/jeedom.json.
	m, loaded, err := newCLIManager(p, stderr, true)
	if err != nil {
		return err
	}
	m.APIURL = loaded.Config.APIURL()
	t, err := m.Tasks.Run(ctx, "api-"+args[1], m.RecreateAPIWork(args[1] == "rotate"))
	if t.ID != "" {
		_ = json.NewEncoder(out).Encode(t)
	}
	return err
}

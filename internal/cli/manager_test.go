package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeedom/jeehost/internal/app"
)

func TestCLIManagerSharedPreamble(t *testing.T) {
	d := t.TempDir()
	p := app.Paths{Config: filepath.Join(d, "etc", "config.json"), StateDir: filepath.Join(d, "state"), RuntimeDir: filepath.Join(d, "run")}
	var steps bytes.Buffer
	m, _, err := newCLIManager(&p, &steps, true)
	if err != nil {
		t.Fatal(err)
	}
	if m.SettingsPath != filepath.Join(d, "etc", "jeedom.json") {
		t.Fatal("réglages hors du répertoire de configuration", m.SettingsPath)
	}
	if m.Tasks.OnStep == nil {
		t.Fatal("progression non transmise")
	}
	m.Tasks.OnStep("étape")
	if steps.String() != "étape\n" {
		t.Fatal(steps.String())
	}
	if m, _, err := newCLIManager(&p, nil, false); err != nil || m.Tasks.OnStep != nil {
		t.Fatal("progression ajoutée sans demande", err)
	}
	if err := os.MkdirAll(filepath.Dir(p.Config), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p.Config, []byte("{invalide"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := newCLIManager(&p, nil, true); err == nil || !strings.Contains(err.Error(), "observation seule") {
		t.Fatal("configuration en observation seule acceptée", err)
	}
}

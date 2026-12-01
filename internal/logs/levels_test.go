package logs

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
)

func TestEmissionLevelAppliesImmediatelyAndPersists(t *testing.T) {
	stateDir := t.TempDir()
	levels, err := OpenLevels(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	logger := levels.Logger(&out, true)
	logger.Info("dropped info")
	logger.Warn("dropped warning")
	logger.Error("visible error")
	if got := out.String(); !strings.HasPrefix(got, "<3>") || !strings.Contains(got, "visible error") || strings.Contains(got, "dropped") {
		t.Fatalf("default output: %q", got)
	}
	if err := levels.Set(Critical); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	logger.Error("dropped error")
	logger.Log(t.Context(), slog.LevelError+4, "visible critical")
	if got := out.String(); !strings.HasPrefix(got, "<2>") || !strings.Contains(got, "visible critical") || strings.Contains(got, "dropped") {
		t.Fatalf("output after update: %q", got)
	}
	reopened, err := OpenLevels(stateDir)
	if err != nil || reopened.Get() != Critical {
		t.Fatalf("saved threshold: %v, %v", reopened.Get(), err)
	}
}

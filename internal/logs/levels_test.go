package logs

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
)

func TestJournalPrioritiesAndEmissionThreshold(t *testing.T) {
	var out bytes.Buffer
	var threshold slog.LevelVar
	logger := NewLogger(&out, true, &threshold).With("subsystem", "jeehost")
	threshold.Set(slog.LevelDebug)
	for _, entry := range []struct {
		level  slog.Level
		prefix string
	}{
		{slog.LevelDebug, "<7>"}, {slog.LevelInfo, "<6>"}, {LevelNotice, "<5>"},
		{slog.LevelWarn, "<4>"}, {slog.LevelError, "<3>"}, {slog.LevelError + 4, "<2>"},
	} {
		out.Reset()
		logger.Log(t.Context(), entry.level, "message")
		if !strings.HasPrefix(out.String(), entry.prefix) {
			t.Fatalf("level %v: got %q, want prefix %q", entry.level, out.String(), entry.prefix)
		}
	}
	threshold.Set(LevelNotice)
	out.Reset()
	logger.Debug("debug")
	logger.Info("info")
	logger.Warn("warning")
	if got := out.String(); !strings.HasPrefix(got, "<4>") || strings.Count(got, "\n") != 1 {
		t.Fatalf("notice threshold: %q", got)
	}
}

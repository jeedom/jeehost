package logs

import (
	"bytes"
	"io"
	"log/slog"
)

const LevelNotice = slog.LevelInfo + 2

func NewLogger(out io.Writer, journal bool, threshold slog.Leveler) *slog.Logger {
	options := &slog.HandlerOptions{Level: threshold}
	options.ReplaceAttr = func(groups []string, attr slog.Attr) slog.Attr {
		if len(groups) != 0 {
			return attr
		}
		// Journald timestamps each entry. Omitting time leaves level first on the stream.
		if journal && attr.Key == slog.TimeKey {
			return slog.Attr{}
		}
		if attr.Key == slog.LevelKey && attr.Value.Any() == LevelNotice {
			return slog.String(slog.LevelKey, "NOTICE")
		}
		return attr
	}
	if journal {
		out = journalWriter{out: out}
	}
	return slog.New(slog.NewTextHandler(out, options))
}

type journalWriter struct{ out io.Writer }

func (w journalWriter) Write(line []byte) (int, error) {
	level, _, _ := bytes.Cut(line, []byte{' '})
	priority := "<6>"
	switch string(level) {
	case "level=DEBUG":
		priority = "<7>"
	case "level=NOTICE":
		priority = "<5>"
	case "level=WARN":
		priority = "<4>"
	case "level=ERROR":
		priority = "<3>"
	case "level=ERROR+4":
		priority = "<2>"
	}
	n, err := w.out.Write(append([]byte(priority), line...))
	return max(0, n-len(priority)), err
}

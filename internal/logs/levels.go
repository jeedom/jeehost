package logs

import (
	"bytes"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sync"

	"github.com/jeedom/jeego/internal/atomicfile"
)

type Level string

const (
	Critical Level = "critical"
	Error    Level = "error"
	Warning  Level = "warning"
	Info     Level = "info"
	Debug    Level = "debug"
)

func (l Level) Valid() bool {
	switch l {
	case Critical, Error, Warning, Info, Debug:
		return true
	default:
		return false
	}
}

func (l Level) slogLevel() slog.Level {
	switch l {
	case Critical:
		return slog.LevelError + 4
	case Warning:
		return slog.LevelWarn
	case Info:
		return slog.LevelInfo
	case Debug:
		return slog.LevelDebug
	default:
		return slog.LevelError
	}
}

// Levels persists the emission threshold for Jeego's live logger.
// One service instance owns the file and serializes edits from all web sessions.
type Levels struct {
	path  string
	mu    sync.Mutex
	saved Level
	live  slog.LevelVar
}

type levelSettings struct {
	Jeego Level `json:"jeego"`
}

func OpenLevels(stateDir string) (*Levels, error) {
	p := &Levels{path: filepath.Join(stateDir, "log-levels.json"), saved: Error}
	p.live.Set(slog.LevelError)
	var saved levelSettings
	if err := atomicfile.ReadJSON(p.path, &saved); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return p, nil
		}
		return p, err
	}
	if !saved.Jeego.Valid() {
		return p, errors.New("niveau de journalisation enregistré invalide")
	}
	p.saved = saved.Jeego
	p.live.Set(p.saved.slogLevel())
	return p, nil
}

func (p *Levels) Get() Level {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.saved
}

func (p *Levels) Set(level Level) error {
	if !level.Valid() {
		return errors.New("niveau de journalisation invalide")
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := atomicfile.WriteJSON(p.path, levelSettings{Jeego: level}); err != nil {
		return err
	}
	p.saved = level
	p.live.Set(level.slogLevel())
	return nil
}

func (p *Levels) Logger(out io.Writer, journal bool) *slog.Logger {
	options := &slog.HandlerOptions{Level: &p.live}
	if journal {
		// Journald already dates each entry. With time omitted, TextHandler
		// writes the built-in level first, ahead of the message and attributes.
		options.ReplaceAttr = func(groups []string, attr slog.Attr) slog.Attr {
			if len(groups) == 0 && attr.Key == slog.TimeKey {
				return slog.Attr{}
			}
			return attr
		}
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

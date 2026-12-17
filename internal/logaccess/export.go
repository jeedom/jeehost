package logaccess

import (
	"context"
	"errors"
	"io"
	"os"
	"time"

	"github.com/jeedom/jeehost/internal/host"
	"github.com/jeedom/jeehost/internal/lock"
	"github.com/jeedom/jeehost/internal/logs"
)

type Access struct {
	Catalog
	Readers chan struct{}
	exports chan struct{}
}

func New(c Catalog) *Access {
	return &Access{Catalog: c, Readers: make(chan struct{}, 4), exports: make(chan struct{}, 1)}
}

// Export builds a sanitized, bounded archive before sending a response.
func (a *Access) Export(ctx context.Context) (*os.File, error) {
	select {
	case a.exports <- struct{}{}:
		defer func() { <-a.exports }()
	default:
		return nil, ErrBusy
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	f, err := os.CreateTemp("", "jeehost-logs-*.zip")
	if err != nil {
		return nil, err
	}
	if err = os.Remove(f.Name()); err != nil {
		f.Close()
		return nil, err
	}
	if err = a.writeArchive(ctx, f); err == nil {
		_, err = f.Seek(0, io.SeekStart)
	}
	if err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

func (a *Access) writeArchive(ctx context.Context, out io.Writer) error {
	archive := logs.NewArchive(out)
	for _, source := range host.JournalSources() {
		name := "hote/" + source.ID + ".log"
		if a.Host == nil {
			archive.Missing(name)
			continue
		}
		s, err := a.Host.ExportLogs(ctx, source.ID)
		if err != nil {
			archive.Missing(name)
			continue
		}
		if err = archive.Add(name, s); err != nil {
			return err
		}
	}
	if a.Installation != nil {
		if err := a.Installation.ExportLogs(ctx, archive); errors.Is(err, lock.ErrBusy) {
			return err
		} else if err != nil && !errors.Is(err, logs.ErrExportFull) {
			archive.Missing("jeedom-et-services/collecte")
		}
	} else {
		archive.Missing("jeedom-et-services/installation")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return archive.Close()
}

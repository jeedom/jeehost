package deploy

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"syscall"

	"github.com/jeedom/jeego/internal/docker"
	"github.com/jeedom/jeego/internal/lock"
	"github.com/jeedom/jeego/internal/logs"
)

// ExportLogs holds the shared operation lock only while collecting; the web
// handler sends an already sanitized archive after releasing this lock.
func (m *Manager) ExportLogs(ctx context.Context, archive *logs.Archive) error {
	l, err := lock.AcquireRead(m.Tasks.LockPath)
	if err != nil {
		return err
	}
	defer l.Close()
	if err = m.exportJeedomFiles(ctx, archive); err != nil {
		if errors.Is(err, logs.ErrExportFull) || ctx.Err() != nil {
			return err
		}
		archive.Missing("jeedom/fichiers")
	}
	e, err := m.serviceEngine(ctx)
	if err != nil {
		return err
	}
	defer e.Close()
	reader, ok := e.(interface {
		ExportLog(context.Context, string, bool) (logs.Snapshot, error)
	})
	if !ok {
		return errors.New("export des journaux Docker indisponible")
	}
	add := func(name string, c docker.Container) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if archive.Full() {
			return logs.ErrExportFull
		}
		s, err := reader.ExportLog(ctx, c.ID, c.Config.Tty)
		if err != nil {
			archive.Missing(name)
			return nil
		}
		return archive.Add(name, s)
	}
	// A familiar name alone is never proof of ownership.
	if s, loadErr := LoadState(m.StatePath); loadErr == nil {
		c, err := e.Container(ctx, ContainerName)
		if err != nil || m.validateContainer(c, s) != nil {
			archive.Missing("jeedom/conteneur.log")
		} else if err = add("jeedom/conteneur.log", c); err != nil {
			return err
		}
	}
	if s, loadErr := m.loadMosquitto(); loadErr == nil {
		c, err := e.Container(ctx, MosquittoName)
		if err != nil || validateMosquitto(c, s) != nil {
			archive.Missing("services/mosquitto.log")
		} else if err = add("services/mosquitto.log", c); err != nil {
			return err
		}
	}
	for _, service := range m.Services() {
		if err := ctx.Err(); err != nil {
			return err
		}
		if service.Error != "" {
			archive.Missing("services/catalogue")
			continue
		}
		if service.ID == "mosquitto" {
			continue
		}
		s, err := m.loadServiceState(service.ID)
		if errors.Is(err, os.ErrNotExist) || s.Removed {
			continue
		}
		prefix := "services/" + logs.SafeName(service.ID) + "/"
		if err != nil {
			archive.Missing(prefix + "etat")
			continue
		}
		containers, err := serviceContainers(ctx, e, s)
		if err != nil {
			archive.Missing(prefix + "conteneurs")
			continue
		}
		for name, c := range containers {
			if err = add(prefix+logs.SafeName(name)+".log", c); err != nil {
				return err
			}
		}
	}
	// Match the existing Logs selector, including standalone/Compose containers.
	items, err := e.Containers(ctx)
	if err != nil {
		archive.Missing("conteneurs/liste")
		return nil
	}
	for i, item := range items {
		if externalProtected(item) || !containerIDPattern.MatchString(item.ID) {
			continue
		}
		c, err := e.Container(ctx, item.ID)
		name := fmt.Sprintf("conteneurs/%04d-%s.log", i, logs.SafeName(strings.TrimPrefix(item.Name, "/")))
		if err != nil || c.ID != item.ID || externalProtected(c) {
			archive.Missing(name)
			continue
		}
		if err = add(name, c); err != nil {
			return err
		}
	}
	return nil
}

func (m *Manager) exportJeedomFiles(ctx context.Context, archive *logs.Archive) error {
	root, err := m.localDataLocked(ctx)
	if err != nil {
		return err
	}
	defer root.Close()
	// Pin the actual non-symlink directory before opening its files.
	// A plugin cannot swap log/ for core/config or a directory on the host.
	volume, err := root.Open(".")
	if err != nil {
		return err
	}
	defer volume.Close()
	// os.Root follows symlinks confined to its root, even with O_NOFOLLOW.
	// openat enforces a truly non-symlink final component relative to this FD.
	fd, err := syscall.Openat(int(volume.Fd()), "log", os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	dir := os.NewFile(uintptr(fd), "log")
	defer dir.Close()
	count := 0
	for {
		entries, readErr := dir.ReadDir(128)
		if readErr != nil && !errors.Is(readErr, io.EOF) {
			return readErr
		}
		for _, entry := range entries {
			if err := ctx.Err(); err != nil {
				return err
			}
			count++
			if count > logs.ExportMaxFiles {
				archive.Missing("jeedom/logs/limite-du-repertoire")
				return nil
			}
			name := fmt.Sprintf("jeedom/logs/%04d-%s", count, logs.SafeName(entry.Name()))
			f, info, err := openExportLog(dir, entry.Name())
			if err != nil {
				archive.Missing(name)
				continue
			}
			var s logs.Snapshot
			if strings.HasSuffix(entry.Name(), ".gz") {
				if info.Size() > logs.ExportMaxTotal {
					f.Close()
					archive.Missing(name)
					continue
				}
				s, err = logs.ReadGzipTail(ctx, io.NewSectionReader(f, 0, info.Size()))
				name = strings.TrimSuffix(name, ".gz") + ".log"
			} else {
				s, err = logs.ReadTail(ctx, f, info.Size())
			}
			f.Close()
			if err != nil || strings.ContainsRune(s.Logs, '\x00') {
				archive.Missing(name)
				continue
			}
			if err = archive.Add(name, s); err != nil {
				return err
			}
		}
		if errors.Is(readErr, io.EOF) {
			return nil
		}
	}
}

func openExportLog(dir *os.File, name string) (*os.File, os.FileInfo, error) {
	fd, err := syscall.Openat(int(dir.Fd()), name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, nil, err
	}
	f := os.NewFile(uintptr(fd), name)
	info, err := f.Stat()
	if err == nil {
		st, ok := info.Sys().(*syscall.Stat_t)
		if !info.Mode().IsRegular() || !ok || st.Nlink != 1 {
			err = errors.New("fichier régulier sans lien requis")
		}
	}
	if err != nil {
		f.Close()
		return nil, nil, err
	}
	return f, info, nil
}

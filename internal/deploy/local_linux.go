package deploy

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/jeedom/jeehost/internal/docker"
	"github.com/jeedom/jeehost/internal/lock"
)

var ErrBackupChanged = errors.New("sauvegarde modifiée depuis le relevé ; actualisez la liste")
var ErrBackupName = errors.New("nom de sauvegarde invalide ; une archive .tar.gz locale est requise")
var coreVersionPattern = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+(?:[-+][a-zA-Z0-9_.-]+)?$`)

type Backup struct {
	Name       string    `json:"name"`
	Size       int64     `json:"size"`
	ModifiedAt time.Time `json:"modified_at"`
	Revision   string    `json:"revision"`
}

// The shared operation lock remains held until the response finishes, including
// ranged requests. Reset, replacement, host maintenance and supervision cannot
// mutate the deployment while a reader uses its files.
type BackupDownload struct {
	*os.File
	Backup Backup
	lock   *lock.Lock
}

func (b *BackupDownload) Close() error {
	return errors.Join(b.File.Close(), b.lock.Close())
}

// Resolve from the local daemon, never from a browser path or a guessed Docker
// data-root. A stopped or missing container is fine; foreign storage is not.
func (m *Manager) localData(ctx context.Context) (*os.Root, *lock.Lock, error) {
	return m.localDataObserved(ctx, nil)
}

// observedJeedom réutilise le client Docker et le conteneur que l'observation
// vient de lire. Container vaut nil lorsque le conteneur était absent.
type observedJeedom struct {
	engine    Engine
	container *docker.Container
}

func (m *Manager) localDataObserved(ctx context.Context, observed *observedJeedom) (*os.Root, *lock.Lock, error) {
	l, err := lock.AcquireRead(m.Tasks.LockPath)
	if err != nil {
		return nil, nil, err
	}
	root, err := m.localDataWith(ctx, observed)
	if err != nil {
		l.Close()
		return nil, nil, err
	}
	return root, l, nil
}

func (m *Manager) localDataLocked(ctx context.Context) (*os.Root, error) {
	return m.localDataWith(ctx, nil)
}

// Sous le verrou partagé, l'état est toujours relu et le volume toujours
// revalidé. Un conteneur déjà observé est revalidé contre cet état relu : un
// remplacement intervenu entre-temps est refusé comme un conflit.
func (m *Manager) localDataWith(ctx context.Context, observed *observedJeedom) (*os.Root, error) {
	s, err := LoadState(m.StatePath)
	if err != nil {
		return nil, errors.New("installation Jeedom enregistrée inaccessible ou invalide")
	}
	if s.Reset != nil || s.Phase != "ready" {
		return nil, errors.New("données indisponibles pendant l’installation ou une réinitialisation en attente")
	}
	if s.ImageChange != nil && s.ImageChange.hasCandidate() {
		s = replacementState(s)
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	var e Engine
	if observed != nil && observed.engine != nil {
		e = observed.engine
	} else {
		observed = nil
		e, _, err = m.connectEngine(ctx)
		if err != nil {
			return nil, err
		}
		defer e.Close()
	}
	v, err := e.Volume(ctx, s.Resources.HTML)
	if err != nil {
		return nil, errors.New("volume des fichiers Jeedom inaccessible")
	}
	if err = s.validateVolume(v, s.Resources.HTML); err != nil {
		return nil, err
	}
	var c *docker.Container
	if observed != nil {
		c = observed.container
	} else if current, err := s.container(ctx, e); err == nil {
		c = &current
	} else if !errors.Is(err, docker.ErrNotFound) {
		return nil, err
	}
	if c != nil {
		if err = m.validateContainer(*c, s); err != nil {
			return nil, err
		}
		for _, mount := range c.Mounts {
			if mount.Name == s.Resources.HTML && mount.Source != "" && filepath.Clean(mount.Source) != filepath.Clean(v.Mountpoint) {
				return nil, conflict("emplacement du volume", s.Resources.HTML)
			}
		}
	}
	if !filepath.IsAbs(v.Mountpoint) || filepath.Clean(v.Mountpoint) == "/" {
		return nil, errors.New("emplacement du volume Jeedom indisponible")
	}
	// Root confines every subsequent lookup even if a container swaps a symlink
	// between checking and opening it. No PHP or other instance code is executed.
	root, err := os.OpenRoot(v.Mountpoint)
	if err != nil {
		return nil, errors.New("stockage local Jeedom inaccessible")
	}
	return root, nil
}

func openRegular(root *os.Root, name string) (*os.File, os.FileInfo, error) {
	f, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, nil, err
	}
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

func (m *Manager) InstalledCore(ctx context.Context) (string, error) {
	return m.installedCore(ctx, nil)
}

func (m *Manager) installedCore(ctx context.Context, observed *observedJeedom) (string, error) {
	root, l, err := m.localDataObserved(ctx, observed)
	if err != nil {
		return "", err
	}
	defer l.Close()
	defer root.Close()
	return readCoreVersion(root)
}

func readCoreVersion(root *os.Root) (string, error) {
	f, info, err := openRegular(root, versionFile)
	if err != nil {
		return "", errors.New("fichier de version du Core inaccessible")
	}
	defer f.Close()
	if info.Size() > 128 {
		return "", errors.New("fichier de version du Core invalide")
	}
	data, err := io.ReadAll(io.LimitReader(f, 129))
	version := strings.TrimSpace(string(data))
	if err != nil || len(data) > 128 || !coreVersionPattern.MatchString(version) {
		return "", errors.New("fichier de version du Core invalide")
	}
	return version, nil
}

func validBackupName(name string) bool {
	return len(name) > len(".tar.gz") && len(name) <= 255 && !strings.HasPrefix(name, ".") && strings.HasSuffix(name, ".tar.gz") && !strings.ContainsAny(name, "/\\") && !strings.ContainsFunc(name, func(c rune) bool { return c < 32 || c == 127 })
}

func backupInfo(name string, info os.FileInfo) Backup {
	return Backup{Name: name, Size: info.Size(), ModifiedAt: info.ModTime().UTC(), Revision: fileRevision(info)}
}

func fileRevision(info os.FileInfo) string {
	st := info.Sys().(*syscall.Stat_t)
	// Bind the selection to this inode and its observed contents, so a list from
	// before a reset or an archive replacement cannot select another file.
	identity := struct {
		Dev, Ino                uint64
		Size, Modified, Changed int64
	}{uint64(st.Dev), st.Ino, info.Size(), info.ModTime().UnixNano(), st.Ctim.Sec*1e9 + st.Ctim.Nsec}
	h := sha256.Sum256(fmt.Appendf(nil, "%d:%d:%d:%d:%d", identity.Dev, identity.Ino, identity.Size, identity.Modified, identity.Changed))
	return hex.EncodeToString(h[:])
}

func (m *Manager) Backups(ctx context.Context) ([]Backup, error) {
	items := []Backup{}
	root, l, err := m.localData(ctx)
	if err != nil {
		return nil, err
	}
	defer l.Close()
	defer root.Close()
	dir, err := root.OpenFile("backup", os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if errors.Is(err, os.ErrNotExist) {
		return items, nil
	}
	if err != nil {
		return nil, errors.New("répertoire des sauvegardes inaccessible")
	}
	defer dir.Close()
	for count := 0; ; {
		entries, readErr := dir.ReadDir(256)
		if readErr != nil && !errors.Is(readErr, io.EOF) {
			return nil, errors.New("lecture du répertoire des sauvegardes impossible")
		}
		count += len(entries)
		if count > 10000 {
			return nil, errors.New("répertoire des sauvegardes trop volumineux (plus de 10 000 entrées)")
		}
		for _, entry := range entries {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if !validBackupName(entry.Name()) || !entry.Type().IsRegular() {
				continue
			}
			f, info, err := openRegular(root, "backup/"+entry.Name())
			if err != nil {
				return nil, errors.New("une archive est inaccessible ou non sûre ; liste non disponible")
			}
			f.Close()
			items = append(items, backupInfo(entry.Name(), info))
		}
		if errors.Is(readErr, io.EOF) {
			break
		}
	}
	slices.SortFunc(items, func(a, b Backup) int {
		if order := b.ModifiedAt.Compare(a.ModifiedAt); order != 0 {
			return order
		}
		return strings.Compare(a.Name, b.Name)
	})
	return items, nil
}

func (m *Manager) OpenBackup(ctx context.Context, name, revision string) (*BackupDownload, error) {
	if !validBackupName(name) {
		return nil, ErrBackupName
	}
	if len(revision) != 64 {
		return nil, ErrBackupChanged
	}
	root, l, err := m.localData(ctx)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	f, item, err := openSelectedBackup(root, name, revision)
	if err != nil {
		l.Close()
		return nil, err
	}
	return &BackupDownload{File: f, Backup: item, lock: l}, nil
}

// Downloads hold the shared lock. Restores already own the exclusive task lock.
func openSelectedBackup(root *os.Root, name, revision string) (*os.File, Backup, error) {
	if !validBackupName(name) {
		return nil, Backup{}, ErrBackupName
	}
	dir, err := root.Lstat("backup")
	if errors.Is(err, os.ErrNotExist) {
		return nil, Backup{}, os.ErrNotExist
	}
	if err != nil {
		return nil, Backup{}, errors.New("répertoire des sauvegardes inaccessible")
	}
	if !dir.IsDir() {
		return nil, Backup{}, ErrBackupChanged
	}
	f, info, err := openRegular(root, "backup/"+name)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, Backup{}, os.ErrNotExist
		}
		return nil, Backup{}, errors.New("archive inaccessible ou non sûre")
	}
	item := backupInfo(name, info)
	if item.Revision != revision {
		f.Close()
		return nil, Backup{}, ErrBackupChanged
	}
	return f, item, nil
}

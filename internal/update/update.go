// Package update replaces only the installed Jeehost binary using GitHub Releases.
package update

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"debug/elf"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/jeedom/jeehost/internal/config"
	"github.com/jeedom/jeehost/internal/service"
	"github.com/jeedom/jeehost/internal/tasks"
)

const BinaryPath = "/usr/local/bin/jeehost"

type Source interface {
	Latest(context.Context) (Release, error)
	Download(context.Context, Asset, io.Writer, int64) error
}
type Service interface {
	Active(context.Context) (bool, error)
	Version(context.Context) (string, error)
	Restart(context.Context) error
}
type Updater struct {
	Source          Source
	Service         Service
	Target          string
	StateDir        string
	RuntimeDir      string
	Arch            string
	ReadVersion     func(context.Context, string) (string, error)
	ExpectedVersion string
	Automatic       bool
	Now             func() time.Time
}
type Result struct {
	Current     string     `json:"current"`
	Latest      string     `json:"latest"`
	Available   bool       `json:"available"`
	Updated     bool       `json:"updated"`
	Restarted   bool       `json:"restarted"`
	PublishedAt *time.Time `json:"published_at,omitempty"`
}

func Default(token string, channel Channel) Updater {
	source := NewGitHub(token)
	source.Channel = channel
	return Updater{Source: source, Service: Systemd{}, Target: BinaryPath, StateDir: config.DefaultStateDir, RuntimeDir: config.DefaultRuntimeDir, Arch: runtime.GOARCH, ReadVersion: BinaryVersion}
}

func (u Updater) resolve(ctx context.Context) (Result, Release, error) {
	current, err := u.ReadVersion(ctx, u.Target)
	if err != nil {
		return Result{}, Release{}, err
	}
	r, err := u.Source.Latest(ctx)
	if err != nil {
		return Result{}, r, err
	}
	latest := strings.TrimPrefix(r.Tag, "v")
	order, err := compare(current, latest)
	if err != nil {
		return Result{}, r, err
	}
	result := Result{Current: current, Latest: latest, Available: order < 0}
	if !r.PublishedAt.IsZero() {
		result.PublishedAt = &r.PublishedAt
	}
	return result, r, nil
}

func (u Updater) Check(ctx context.Context) (Result, error) {
	r, _, err := u.resolve(ctx)
	return r, err
}

func (u Updater) Run(ctx context.Context) (Result, error) {
	var result Result
	m := tasks.New(u.StateDir, u.RuntimeDir)
	if err := m.Recover(); err != nil {
		return result, err
	}
	_, err := m.Run(ctx, "self-update", func(ctx context.Context, p *tasks.Progress) error {
		info, err := os.Lstat(u.Target)
		if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > maxArchive {
			return errors.New("binaire installé absent ou invalide ; lancez d'abord jeehost install service")
		}
		if err := p.Step("Recherche de la dernière release publiée de Jeehost"); err != nil {
			return err
		}
		var release Release
		result, release, err = u.resolve(ctx)
		if err != nil {
			return err
		}
		if u.ExpectedVersion != "" && result.Latest != u.ExpectedVersion {
			return errors.New("la dernière release a changé ; vérifiez à nouveau les mises à jour avant de confirmer")
		}
		order, err := compare(result.Current, result.Latest)
		if err != nil {
			return err
		}
		if order > 0 {
			return p.Step("Version installée plus récente que la dernière release ; aucun downgrade")
		}
		if u.Automatic {
			if err := u.automaticPolicy(result, false); err != nil {
				return err
			}
		}
		if order == 0 {
			active, err := u.Service.Active(ctx)
			if err != nil {
				return err
			}
			if active {
				running, err := u.Service.Version(ctx)
				if err != nil {
					return err
				}
				if running != result.Latest {
					// A previous updater may have died between replacement and restart.
					old, err := u.ReadVersion(ctx, u.Target+".previous")
					if err != nil || old != running {
						return errors.New("binaire à jour mais service d'une autre version ; sauvegarde de reprise non reconnue, intervention requise")
					}
					if err := p.Step("Reprise : redémarrage du service avec le binaire déjà à jour"); err != nil {
						return err
					}
					if err := u.restartOrRollback(ctx, result.Latest, true); err != nil {
						return err
					}
					result.Restarted = true
				}
			}
			return p.Step("Jeehost est déjà à jour")
		}
		return u.apply(ctx, p, &result, release)
	})
	return result, err
}

func (u Updater) apply(ctx context.Context, p *tasks.Progress, result *Result, r Release) (err error) {
	// Release and asset IDs remain pinned even if latest changes while downloading.
	name := "jeehost_linux_" + u.Arch + ".tar.gz"
	archive, err := asset(r, name, maxArchive)
	if err != nil {
		return err
	}
	sums, err := asset(r, "SHA256SUMS", 65536)
	if err != nil {
		return err
	}
	if err := p.Step("Téléchargement et vérification SHA-256 de " + r.Tag + " (" + u.Arch + ")"); err != nil {
		return err
	}
	dir, err := os.MkdirTemp(filepath.Dir(u.Target), ".jeehost-update-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	var checksums bytes.Buffer
	if err := u.Source.Download(ctx, sums, &checksums, 65536); err != nil {
		return err
	}
	wanted, err := checksum(&checksums, name)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(dir, "release.tar.gz"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	hash := sha256.New()
	err = u.Source.Download(ctx, archive, io.MultiWriter(f, hash), maxArchive)
	if err == nil {
		err = f.Sync()
	}
	err = errors.Join(err, f.Close())
	if err != nil {
		return err
	}
	if hex.EncodeToString(hash.Sum(nil)) != wanted {
		return errors.New("SHA-256 incorrect : le binaire installé est conservé")
	}
	candidate, err := extract(filepath.Join(dir, "release.tar.gz"), dir, u.Arch)
	if err != nil {
		return err
	}
	version, err := u.ReadVersion(ctx, candidate)
	if err != nil {
		return err
	}
	if version != result.Latest {
		return errors.New("la version du binaire téléchargé ne correspond pas à la release")
	}
	active, err := u.Service.Active(ctx)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := p.Step("Sauvegarde du binaire " + result.Current + " puis remplacement atomique par " + result.Latest); err != nil {
		return err
	}
	if u.Automatic {
		// Persist the block before replacement: even a killed worker or a power
		// loss cannot cause an automatic retry of a possibly broken version.
		if err := u.automaticPolicy(*result, true); err != nil {
			return err
		}
	}
	if err := backup(u.Target, u.Target+".previous"); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := os.Rename(candidate, u.Target); err != nil {
		return err
	}
	// From this point, every ordinary error restores the previous binary.
	replaced := true
	defer func() {
		if err != nil && replaced {
			err = errors.Join(err, u.rollback(active))
		}
	}()
	if err := syncDir(filepath.Dir(u.Target)); err != nil {
		return err
	}
	if active {
		if err := p.Step("Redémarrage et contrôle de la version du service Jeehost"); err != nil {
			return err
		}
		if err := u.restart(ctx, result.Latest); err != nil {
			return err
		}
	}
	if err := p.Step("Mise à jour Jeehost terminée ; configuration et données conservées"); err != nil {
		return err
	}
	if u.Automatic {
		if err := editAutomatic(u.StateDir, u.RuntimeDir, func(s *automaticState) error {
			for i, version := range s.BlockedVersions {
				if version == result.Latest {
					s.BlockedVersions = append(s.BlockedVersions[:i], s.BlockedVersions[i+1:]...)
					break
				}
			}
			s.Message, s.Error = "Mise à jour automatique vers "+result.Latest+" terminée.", ""
			return nil
		}); err != nil {
			return err
		}
	}
	replaced = false
	result.Updated = true
	result.Restarted = active
	return nil
}

func (u Updater) restart(ctx context.Context, wanted string) error {
	if err := u.Service.Restart(ctx); err != nil {
		return errors.New("le nouveau service Jeehost n'a pas démarré")
	}
	actual, err := u.Service.Version(ctx)
	if err != nil || actual != wanted {
		return errors.New("le service n'exécute pas la version attendue")
	}
	return nil
}

func (u Updater) restartOrRollback(ctx context.Context, wanted string, active bool) error {
	if err := u.restart(ctx, wanted); err != nil {
		return errors.Join(err, u.rollback(active))
	}
	return nil
}

func (u Updater) rollback(active bool) error {
	// A cancelled SSH/CLI context must not cancel recovery of the old service.
	// Le redémarrage de l'ancien service peut lui aussi durer jusqu'à
	// TimeoutStartSec ; garder une marge pour la lecture de version.
	ctx, cancel := context.WithTimeout(context.Background(), service.RestartTimeout+30*time.Second)
	defer cancel()
	previous := u.Target + ".previous"
	old, err := u.ReadVersion(ctx, previous)
	if err != nil {
		return errors.New("restauration automatique impossible : sauvegarde du binaire illisible")
	}
	if err := backup(previous, u.Target); err != nil {
		return errors.New("restauration automatique du binaire impossible ; conservez le fichier .previous")
	}
	if active {
		if err := u.restart(ctx, old); err != nil {
			return errors.New("ancien binaire restauré ; redémarrage du service en échec, intervention requise")
		}
	}
	return errors.New("ancien binaire restauré")
}

func backup(source, target string) error {
	info, err := os.Lstat(source)
	if err != nil || !info.Mode().IsRegular() {
		return errors.New("source de sauvegarde non régulière")
	}
	if existing, err := os.Lstat(target); err == nil && !existing.Mode().IsRegular() {
		return errors.New("destination de sauvegarde non régulière ; conservée")
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(target), ".jeehost-link-")
	if err != nil {
		return err
	}
	name := f.Name()
	f.Close()
	os.Remove(name)
	defer os.Remove(name)
	if err := os.Link(source, name); err != nil {
		return err
	}
	if err := os.Rename(name, target); err != nil {
		return err
	}
	return syncDir(filepath.Dir(target))
}

func syncDir(path string) error {
	d, err := os.Open(path)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

func extract(archive, dir, arch string) (string, error) {
	f, err := os.Open(archive)
	if err != nil {
		return "", err
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		return "", errors.New("archive gzip invalide")
	}
	defer z.Close()
	limited := &io.LimitedReader{R: z, N: 2*maxArchive + 1}
	tr := tar.NewReader(limited)
	found := ""
	for entries := 0; ; entries++ {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil || entries >= 16 {
			return "", errors.New("archive tar invalide ou trop volumineuse")
		}
		if h.Typeflag != tar.TypeReg || h.Size < 0 || h.Size > maxArchive || h.Name != path.Clean(h.Name) || strings.HasPrefix(h.Name, "/") || strings.HasPrefix(h.Name, "../") {
			return "", errors.New("entrée d'archive non autorisée")
		}
		if h.Name != "jeehost" {
			continue
		}
		if found != "" {
			return "", errors.New("binaire dupliqué dans l'archive")
		}
		found = filepath.Join(dir, "jeehost")
		out, err := os.OpenFile(found, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0755)
		if err != nil {
			return "", err
		}
		err = out.Chmod(0755)
		if err == nil {
			_, err = io.CopyN(out, tr, h.Size)
		}
		if err == nil {
			err = out.Sync()
		}
		err = errors.Join(err, out.Close())
		if err != nil {
			return "", err
		}
	}
	if _, err := io.Copy(io.Discard, limited); err != nil {
		return "", errors.New("archive gzip incomplète")
	}
	if limited.N == 0 {
		return "", errors.New("archive décompressée trop volumineuse")
	}
	if found == "" {
		return "", errors.New("binaire jeehost absent de l'archive")
	}
	if err := checkELF(found, arch); err != nil {
		return "", err
	}
	return found, nil
}

func checkELF(file, arch string) error {
	f, err := elf.Open(file)
	if err != nil {
		return errors.New("le téléchargement ne contient pas un exécutable ELF valide")
	}
	defer f.Close()
	wanted := map[string]elf.Machine{"amd64": elf.EM_X86_64, "arm64": elf.EM_AARCH64}[arch]
	if wanted == elf.EM_NONE || f.Class != elf.ELFCLASS64 || f.Data != elf.ELFDATA2LSB || f.Machine != wanted || (f.Type != elf.ET_EXEC && f.Type != elf.ET_DYN) {
		return errors.New("architecture du binaire incorrecte")
	}
	return nil
}

// BinaryVersion also supports the text format of the original 0.1.0 binary.
func BinaryVersion(ctx context.Context, file string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, file, "--version")
	cmd.Env = []string{"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"}
	var out bytes.Buffer
	cmd.Stdout = &boundedOutput{buf: &out, limit: 4096}
	cmd.Stderr = io.Discard
	if err := cmd.Run(); err != nil {
		return "", errors.New("impossible de lire la version du binaire Jeehost")
	}
	parts := strings.Fields(out.String())
	if len(parts) < 2 || parts[0] != "jeehost" {
		return "", errors.New("sortie de version Jeehost invalide")
	}
	if _, err := parseVersion(parts[1]); err != nil {
		return "", fmt.Errorf("version du binaire invalide : %w", err)
	}
	return parts[1], nil
}

type boundedOutput struct {
	buf   *bytes.Buffer
	limit int
}

func (w *boundedOutput) Write(p []byte) (int, error) {
	if len(p) > w.limit-w.buf.Len() {
		return 0, errors.New("sortie trop volumineuse")
	}
	return w.buf.Write(p)
}

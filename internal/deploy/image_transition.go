package deploy

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/jeedom/jeego/internal/docker"
	"github.com/jeedom/jeego/internal/tasks"
)

const (
	ImageDirect  = "direct"
	ImageBackup  = "backup"
	ImageRestore = "restore"
)

// Empty strategy defaults to a backup at user-facing entry points. Existing
// internal recreations and persisted plans without a strategy keep their meaning.
type ImageTransitionRequest struct {
	Version    string `json:"version"`
	Target     string `json:"target"`
	Strategy   string `json:"strategy"`
	InstanceID string `json:"instance_id"`
	Confirm    bool   `json:"confirm"`
	Force      bool   `json:"force"`
}

func (r ImageTransitionRequest) Validate() error {
	if !r.Confirm || (r.Strategy != "" && r.Strategy != ImageDirect && r.Strategy != ImageBackup && r.Strategy != ImageRestore) || (r.Version != "" && r.Target != "") {
		return errors.New("confirmez le changement d’image et choisissez direct, backup ou restore")
	}
	if r.Strategy == ImageRestore && r.InstanceID == "" {
		return errors.New("identité de l’installation requise avant la réinitialisation")
	}
	return nil
}

func (m *Manager) ImageTransitionWork(r ImageTransitionRequest) tasks.Work {
	return func(ctx context.Context, p *tasks.Progress) error {
		if err := r.Validate(); err != nil {
			return err
		}
		strategy := r.Strategy
		if strategy == "" {
			strategy = ImageBackup
		}
		return m.replaceImageWork(replacementOptions{version: r.Version, revert: r.Target, force: r.Force, strategy: strategy, instanceID: r.InstanceID})(ctx, p)
	}
}

func (c *ImageChange) hasCandidate() bool {
	return c.Phase == "creating" || c.Phase == "created" || c.Phase == "started" || c.Phase == "restoring" || c.Phase == "restored" || c.Phase == "stopping"
}

func validImageChangePhase(p string) bool {
	switch p {
	case "prepared", "removing", "removing-html", "removing-sql", "creating", "created", "started", "restoring", "restored", "stopping":
		return true
	}
	return false
}

func validTransitionID(id string) bool {
	b, err := hex.DecodeString(id)
	return err == nil && len(b) == 16 && id == strings.ToLower(id)
}

func (c *ImageChange) validateTransition(oldID string) error {
	bad := func() error {
		return errors.New("plan de sauvegarde/restauration d’image invalide ; aucune suppression autorisée")
	}
	if c.Strategy != "" && c.Strategy != ImageDirect && c.Strategy != ImageBackup && c.Strategy != ImageRestore {
		return bad()
	}
	backup := c.Strategy == ImageBackup || c.Strategy == ImageRestore
	if backup != (c.BackupID != "") || (backup && !validTransitionID(c.BackupID)) {
		return bad()
	}
	if c.BackupSHA256 != "" && !digestPattern.MatchString("sha256:"+c.BackupSHA256) {
		return bad()
	}
	if !backup && c.BackupSHA256 != "" {
		return bad()
	}
	if backup && c.Phase != "prepared" && c.BackupSHA256 == "" {
		return bad()
	}
	if c.Strategy == ImageRestore {
		if !validTransitionID(c.ResetInstanceID) || c.ResetInstanceID == oldID || c.APIBootRotation {
			return bad()
		}
	} else if c.ResetInstanceID != "" || c.Phase == "removing-html" || c.Phase == "removing-sql" || c.Phase == "restoring" || c.Phase == "restored" || c.Phase == "stopping" {
		return bad()
	}
	return nil
}

type maintenanceExecutor interface {
	ExecMaintenance(context.Context, string, []string) ([]byte, error)
}

// Core scripts can print secrets and can signal errors without a nonzero exit.
// Keep only a bounded tail in PHP, require the explicit success marker, and
// return a small result. flock and timeout apply even after Jeego disconnects.
func coreMaintenance(ctx context.Context, e Engine, id, operation, extra string) ([]byte, error) {
	x, ok := e.(maintenanceExecutor)
	if !ok {
		return nil, errors.New("commandes de sauvegarde/restauration Jeedom indisponibles")
	}
	script := `$tail = ''; ob_start(function($s) use (&$tail) { $tail = substr($tail.$s, -16384); return ''; }, 4096); try { ` + extra + ` $NO_CLOUD_BACKUP = true; require '/var/www/html/install/` + operation + `.php'; ob_end_flush(); if (strpos($tail, '[END ` + strings.ToUpper(operation) + ` SUCCESS]') === false) { exit(1); } `
	if operation == "backup" {
		script += `echo json_encode(array('path' => realpath($backup_fullname)));`
	} else {
		script += `if (file_put_contents($marker, $checksum, LOCK_EX) === false) { exit(1); } echo 'JEEGO_RESTORE_OK';`
	}
	script += ` } catch (Throwable $e) { while (ob_get_level()) { ob_end_clean(); } exit(1); }`
	return x.ExecMaintenance(ctx, id, []string{"flock", "--nonblock", "/tmp/jeego-image-maintenance.lock", "timeout", "--signal=TERM", "--kill-after=30s", "1800s", "php", "-r", script})
}

func imageVolumeRoot(ctx context.Context, e Engine, s State) (*os.Root, error) {
	v, err := e.Volume(ctx, HTMLVolume)
	if err != nil {
		return nil, err
	}
	if err = validateResetVolume(v, s.ID, HTMLVolume); err != nil {
		return nil, err
	}
	if !filepath.IsAbs(v.Mountpoint) || filepath.Clean(v.Mountpoint) == "/" {
		return nil, errors.New("emplacement du volume Jeedom indisponible")
	}
	return os.OpenRoot(v.Mountpoint)
}

type contextReader struct {
	ctx context.Context
	r   io.Reader
}

func (r contextReader) Read(b []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(b)
}

// Read the whole gzip stream (including its CRC) without loading it into RAM.
// A successful PHP exit alone does not prove that tar produced a usable backup.
func checkImageBackup(ctx context.Context, f *os.File) (string, error) {
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return "", err
	}
	h := sha256.New()
	gz, err := gzip.NewReader(io.TeeReader(contextReader{ctx, f}, h))
	if err != nil {
		return "", err
	}
	defer gz.Close()
	t := tar.NewReader(gz)
	database, core := false, false
	for {
		header, err := t.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return "", err
		}
		name := strings.TrimPrefix(header.Name, "./")
		if header.Typeflag == tar.TypeReg && header.Size > 0 {
			database = database || name == "DB_backup.sql"
			core = core || name == "core/config/version"
		}
	}
	if _, err = io.Copy(io.Discard, gz); err != nil {
		return "", err
	}
	if !database || !core {
		return "", errors.New("archive Jeedom incomplète : base SQL ou version du Core absente")
	}
	_, err = f.Seek(0, io.SeekStart)
	return hex.EncodeToString(h.Sum(nil)), err
}

func (m *Manager) imageBackupPath(c *ImageChange) string {
	return filepath.Join(filepath.Dir(m.StatePath), "image-backups", c.BackupID+".tar.gz")
}

func (m *Manager) openImageBackup(ctx context.Context, c *ImageChange) (*os.File, error) {
	root, err := os.OpenRoot(filepath.Dir(m.imageBackupPath(c)))
	if err != nil {
		return nil, err
	}
	defer root.Close()
	f, _, err := openRegular(root, filepath.Base(m.imageBackupPath(c)))
	if err != nil {
		return nil, err
	}
	sum, err := checkImageBackup(ctx, f)
	if err != nil || sum != c.BackupSHA256 {
		f.Close()
		return nil, errors.New("sauvegarde protégée absente, incomplète ou modifiée ; opération bloquée")
	}
	return f, nil
}

func (m *Manager) backupImage(ctx context.Context, e Engine, s *State, p *tasks.Progress) error {
	c := s.ImageChange
	if c.BackupSHA256 != "" {
		f, err := m.openImageBackup(ctx, c)
		if err == nil {
			f.Close()
		}
		return err
	}
	container, err := e.Container(ctx, ContainerName)
	if err != nil {
		return err
	}
	if err = m.validateContainer(container, *s); err != nil {
		return err
	}
	if !container.State.Running || container.State.Paused || container.State.Restarting {
		return errors.New("démarrez Jeedom pour effectuer sa sauvegarde avant le changement d’image")
	}
	if err = p.Step("Sauvegarde Jeedom avant le changement d’image"); err != nil {
		return err
	}
	out, err := coreMaintenance(ctx, e, container.ID, "backup", "")
	if err != nil {
		return errors.New("sauvegarde Jeedom échouée ou interrompue ; aucun changement d’image ni effacement")
	}
	var result struct {
		Path string `json:"path"`
	}
	if json.Unmarshal(out, &result) != nil || !strings.HasPrefix(result.Path, "/var/www/html/") {
		return errors.New("sauvegarde introuvable dans les fichiers Jeedom ; aucun effacement")
	}
	root, err := imageVolumeRoot(ctx, e, *s)
	if err != nil {
		return err
	}
	defer root.Close()
	f, info, err := openRegular(root, strings.TrimPrefix(result.Path, "/var/www/html/"))
	if err != nil {
		return err
	}
	defer f.Close()
	sum, err := checkImageBackup(ctx, f)
	if err != nil {
		return fmt.Errorf("sauvegarde non valide ; aucun effacement : %w", err)
	}
	if err = f.Sync(); err != nil {
		return err
	}
	path := m.imageBackupPath(c)
	if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".backup-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	n, err := io.Copy(tmp, contextReader{ctx, f})
	if err != nil || n != info.Size() {
		return errors.New("copie de sauvegarde incomplète ; aucun effacement")
	}
	copySum, err := checkImageBackup(ctx, tmp)
	if err != nil || copySum != sum {
		return errors.New("copie de sauvegarde non valide ; aucun effacement")
	}
	if err = tmp.Sync(); err != nil {
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	if err = os.Rename(tmp.Name(), path); err != nil {
		return err
	}
	dir, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	err = dir.Sync()
	dir.Close()
	if err != nil {
		return err
	}
	c.BackupSHA256 = sum
	return SaveState(m.StatePath, *s)
}

func (m *Manager) resetImageVolumes(ctx context.Context, e Engine, s *State, p *tasks.Progress) error {
	c := s.ImageChange
	for _, step := range []struct{ phase, volume, next string }{{"removing-html", HTMLVolume, "removing-sql"}, {"removing-sql", SQLVolume, "creating"}} {
		if c.Phase != step.phase {
			continue
		}
		backup, err := m.openImageBackup(ctx, c)
		if err != nil {
			return err
		}
		backup.Close()
		if _, err = e.Container(ctx, ContainerName); !errors.Is(err, docker.ErrNotFound) {
			return errors.New("conteneur présent ou contrôle impossible ; effacement refusé")
		}
		if err = m.resetStorage(ctx, e, s.ID, true); err != nil {
			return err
		}
		if err = p.Step("Réinitialisation des données Jeedom : " + step.volume); err != nil {
			return err
		}
		if v, err := e.Volume(ctx, step.volume); err == nil {
			if err = validateResetVolume(v, s.ID, step.volume); err != nil {
				return err
			}
			if err = e.RemoveVolume(ctx, step.volume); err != nil {
				return err
			}
		} else if !errors.Is(err, docker.ErrNotFound) {
			return err
		}
		c.Phase = step.next
		if err = SaveState(m.StatePath, *s); err != nil {
			return err
		}
	}
	if c.Phase == "creating" {
		candidate := replacementState(*s)
		if err := m.resetStorage(ctx, e, candidate.ID, true); err != nil {
			return err
		}
		for _, name := range []string{HTMLVolume, SQLVolume} {
			if _, err := e.Volume(ctx, name); errors.Is(err, docker.ErrNotFound) {
				if err = e.CreateVolume(ctx, name, labels(candidate.ID, volumeRole(name))); err != nil {
					return err
				}
			} else if err != nil {
				return err
			}
		}
	}
	return nil
}

func (m *Manager) restoreImageBackup(ctx context.Context, e Engine, s State, p *tasks.Progress) error {
	c := s.ImageChange
	f, err := m.openImageBackup(ctx, c)
	if err != nil {
		return err
	}
	defer f.Close()
	candidate := replacementState(s)
	root, err := imageVolumeRoot(ctx, e, candidate)
	if err != nil {
		return err
	}
	defer root.Close()
	if err = root.MkdirAll("backup", 0750); err != nil {
		return err
	}
	name := "backup/backup-jeego-image-" + c.BackupID + ".tar.gz"
	tmpName := name + ".tmp"
	if err = root.Remove(tmpName); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	tmp, err := root.OpenFile(tmpName, os.O_CREATE|os.O_EXCL|os.O_WRONLY|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return err
	}
	defer tmp.Close()
	defer root.Remove(tmpName)
	if _, err = io.Copy(tmp, contextReader{ctx, f}); err != nil {
		return err
	}
	info, err := root.Stat(".")
	if err != nil {
		return err
	}
	owner, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return errors.New("propriétaire du volume Jeedom indisponible")
	}
	if err = root.Chown("backup", int(owner.Uid), int(owner.Gid)); err != nil {
		return err
	}
	if err = tmp.Chown(int(owner.Uid), int(owner.Gid)); err != nil {
		return err
	}
	if err = tmp.Chmod(0640); err != nil {
		return err
	}
	if err = tmp.Sync(); err != nil {
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	if err = root.Rename(tmpName, name); err != nil {
		return err
	}
	dir, err := root.Open("backup")
	if err != nil {
		return err
	}
	err = dir.Sync()
	dir.Close()
	if err != nil {
		return err
	}
	if err = p.Step("Restauration de la sauvegarde Jeedom sur la nouvelle image"); err != nil {
		return err
	}
	extra := `$BACKUP_FILE = '/var/www/html/` + name + `'; $checksum = '` + c.BackupSHA256 + `'; $marker = '/var/www/html/backup/.jeego-restore-` + c.BackupID + `'; if (@file_get_contents($marker) === $checksum) { ob_end_clean(); echo 'JEEGO_RESTORE_OK'; return; }`
	out, err := coreMaintenance(ctx, e, candidate.ContainerID, "restore", extra)
	if err != nil || string(out) != "JEEGO_RESTORE_OK" {
		return errors.New("restauration Jeedom non confirmée ; maintenance et sauvegarde protégée conservées, reprenez le changement d’image")
	}
	return nil
}

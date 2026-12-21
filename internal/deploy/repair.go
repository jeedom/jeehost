package deploy

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"time"

	"github.com/jeedom/jeehost/internal/docker"
	"github.com/jeedom/jeehost/internal/tasks"
	"golang.org/x/sys/unix"
)

// HostChange already fences supervision, reboot, reset and image replacement.
// Keep the rollback journal there until the original mode has been restored.
type RepairPlan struct {
	ID          string              `json:"id"`
	Action      string              `json:"action"`
	Files       map[string]bool     `json:"files,omitempty"` // true when the original existed
	Permissions map[string]fileMode `json:"permissions,omitempty"`
}

type fileMode struct {
	UID  uint32      `json:"uid"`
	GID  uint32      `json:"gid"`
	Mode os.FileMode `json:"mode"`
}

var coreParts = []string{"core", "desktop", "mobile", "3rdparty", "install", "index.php", "vendor"}
var permissionPaths = []string{".", "log", "backup", "plugins", "data", "core/config", "core/config/common.config.php"}

func (r RepairPlan) valid() bool {
	if !validTransitionID(r.ID) {
		return false
	}
	switch r.Action {
	case "core", "vendor", "cache", "permissions":
	default:
		return false
	}
	for name, exists := range r.Files {
		if !(r.Action == "core" && slices.Contains(coreParts, name) || r.Action == "vendor" && name == "vendor" || r.Action == "cache" && name == "cache.tar.gz" && exists) {
			return false
		}
	}
	for name, v := range r.Permissions {
		if r.Action != "permissions" || !slices.Contains(permissionPaths, name) || v.Mode != v.Mode.Perm() {
			return false
		}
	}
	return true
}

func (r RepairPlan) dir() string { return ".jeehost-repair-" + r.ID }

func (r *RepairPlan) prepare(ctx context.Context, e Engine, s State, root *os.Root, stateDir string) error {
	dir := r.dir()
	if err := root.Mkdir(dir+"/old", 0700); err != nil {
		return err
	}
	if err := root.Mkdir(dir+"/new", 0700); err != nil {
		return err
	}
	if r.Action == "permissions" {
		r.Permissions = map[string]fileMode{}
		for _, name := range permissionPaths {
			f, err := permissionTarget(root, name)
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			if err != nil {
				return err
			}
			info, err := f.Stat()
			f.Close()
			if err != nil {
				return err
			}
			st := info.Sys().(*syscall.Stat_t)
			r.Permissions[name] = fileMode{st.Uid, st.Gid, info.Mode().Perm()}
		}
		return nil
	}
	names := []string{"cache.tar.gz"}
	if r.Action != "cache" {
		names = []string{"vendor"}
		if r.Action == "core" {
			names = coreParts
		}
		// A Core update or a credential change during staging invalidates the copy.
		files := []string{"composer.json", "composer.lock"}
		if r.Action == "core" {
			files = append(files, "core/config/common.config.php", "core/config/version")
		}
		revisions := map[string]string{}
		for _, name := range files {
			f, info, err := openRegular(root, name)
			if err != nil {
				return errors.New("fichier absent ou invalide avant préparation : " + name)
			}
			f.Close()
			revisions[name] = backupInfo(name, info).Revision
		}
		// Never bind a path under the application-writable volume to Docker.
		// Only expose an empty, private staging area.
		stage, err := os.MkdirTemp(stateDir, ".rescue-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(stage)
		if err := os.Chown(stage, 33, 33); err != nil {
			return err
		}
		err = rescueHelper(ctx, e, s, stage, r.Action == "vendor", func(id string) error {
			out, err := rescueExec(ctx, e, id, "bash", "-c", rescueStage, "jeehost", r.Action)
			if err != nil || string(out) != "READY" {
				return errors.New("préparation impossible, vérifiez la version du Core, composer.lock, l’espace libre et l’accès aux dépôts")
			}
			return nil
		})
		if err != nil {
			return err
		}
		for name, revision := range revisions {
			info, err := root.Lstat(name)
			if err != nil || backupInfo(name, info).Revision != revision {
				return errors.New("configuration ou dépendances modifiées pendant la préparation")
			}
		}
		dest, err := root.OpenFile(dir, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_DIRECTORY, 0)
		if err != nil {
			return err
		}
		defer dest.Close()
		if err := unix.Renameat(unix.AT_FDCWD, stage, int(dest.Fd()), "new"); err != nil {
			return errors.New("transfert impossible, vérifiez que Jeehost et le volume Jeedom sont sur le même système de fichiers")
		}
	}
	r.Files = map[string]bool{}
	for _, name := range names {
		if r.Action != "cache" {
			info, err := root.Lstat(dir + "/new/" + name)
			if errors.Is(err, os.ErrNotExist) && name != "core" && name != "vendor" && name != "index.php" {
				continue
			}
			if err != nil || (name == "index.php" && !info.Mode().IsRegular()) || (name != "index.php" && !info.IsDir()) {
				return errors.New("copie de secours incomplète")
			}
		}
		info, err := root.Lstat(name)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if err == nil && info.Mode()&os.ModeSymlink != 0 {
			return errors.New("lien symbolique inattendu, intervention refusée")
		}
		if err == nil || r.Action != "cache" {
			r.Files[name] = err == nil
		}
	}
	return nil
}

func permissionTarget(root *os.Root, name string) (*os.File, error) {
	if name == "core/config/common.config.php" {
		f, _, err := openRegular(root, name)
		return f, err
	}
	return root.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_DIRECTORY, 0)
}

// Never chmod a whole tree. Use the same opened inode for type, owner and
// mode checks. The supported Debian images use uid/gid 33 for www-data.
func (r RepairPlan) apply(root *os.Root, undo bool) error {
	dir := r.dir()
	for name, mode := range r.Permissions {
		f, err := permissionTarget(root, name)
		if err != nil {
			return err
		}
		if !undo {
			mode = fileMode{33, 33, 0755}
			if name == "core/config/common.config.php" {
				mode.Mode = 0640
			}
		}
		err = f.Chown(int(mode.UID), int(mode.GID))
		if err == nil {
			err = f.Chmod(mode.Mode)
		}
		f.Close()
		if err != nil {
			return err
		}
	}
	for name, exists := range r.Files {
		old, next := dir+"/old/"+name, dir+"/new/"+name
		if undo {
			// Either rename may have completed before an interruption.
			if exists {
				if _, err := root.Lstat(old); errors.Is(err, os.ErrNotExist) {
					continue
				} else if err != nil {
					return err
				}
			} else if _, err := root.Lstat(next); err == nil {
				continue // The original was absent and the new file was never installed.
			} else if !errors.Is(err, os.ErrNotExist) {
				return err
			}
			if _, err := root.Lstat(name); err == nil {
				if err = root.Rename(name, next); err != nil {
					return err
				}
			} else if !errors.Is(err, os.ErrNotExist) {
				return err
			}
			if exists {
				if err := root.Rename(old, name); err != nil {
					return err
				}
			}
			continue
		}
		if exists {
			if err := root.Rename(name, old); err != nil {
				return err
			}
		} else if _, err := root.Lstat(name); !errors.Is(err, os.ErrNotExist) {
			return errors.New("fichier apparu pendant la préparation")
		}
		if r.Action != "cache" {
			if err := root.Rename(next, name); err != nil {
				return err
			}
		}
	}
	for _, path := range []string{".", dir, dir + "/old", dir + "/new"} {
		d, err := root.Open(path)
		if err != nil {
			return err
		}
		err = d.Sync()
		d.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

func (m *Manager) repair(ctx context.Context, e Engine, s State, c docker.Container, root *os.Root, p *tasks.Progress, action string) error {
	if action == "safe" || action == "normal" {
		if !c.State.Running || s.Desired != "running" {
			return errors.New("démarrez le conteneur pour accéder à MariaDB")
		}
		if err := p.Step("Modification transactionnelle des activations de plugins et redémarrage de Jeedom"); err != nil {
			return err
		}
		out, err := rescuePHP(ctx, e, c.ID, action)
		if err != nil || string(out) != "OK" {
			return errors.New("changement du mode plugins non confirmé, relancez le diagnostic")
		}
		return m.ActionWork("restart", "")(ctx, p)
	}
	if action == "rollback" {
		return m.finishRepair(ctx, e, s, root, p, true)
	}
	if action == "core" || action == "vendor" {
		if err := m.CheckSpace(root.Name()); err != nil {
			return err
		}
	}
	if err := p.Step("Préparation de la réparation " + action + " et du retour arrière"); err != nil {
		return err
	}
	plan := &RepairPlan{ID: p.ID(), Action: action}
	if err := root.Mkdir(plan.dir(), 0700); err != nil {
		return err
	}
	if err := plan.prepare(ctx, e, s, root, filepath.Dir(m.StatePath)); err != nil {
		root.RemoveAll(plan.dir())
		return err
	}
	// Preparation can take minutes. Recheck ownership, intent and Core activity
	// before crossing the first disruptive boundary.
	latest, err := s.container(ctx, e)
	if err != nil || m.validateContainer(latest, s) != nil || m.checkStorage(ctx, e, s) != nil || latest.State.Running != c.State.Running || latest.State.Paused || latest.State.Restarting {
		root.RemoveAll(plan.dir())
		return errors.New("installation modifiée pendant la préparation")
	}
	if err := requireIdle(ctx, e, latest); err != nil {
		root.RemoveAll(plan.dir())
		return err
	}
	s.HostChange = &HostChange{Mode: s.Mode, PreviousMode: s.PreviousMode, WasRunning: c.State.Running, Repair: plan}
	s.Mode = "maintenance"
	if err = SaveState(m.StatePath, s); err != nil {
		return err
	}
	if err = m.finishRepair(ctx, e, s, root, p, false); err != nil {
		rollback, cancel := context.WithTimeout(context.WithoutCancel(ctx), 4*time.Minute)
		defer cancel()
		current, loadErr := LoadState(m.StatePath)
		if loadErr != nil || current.HostChange == nil || current.HostChange.Repair == nil || current.HostChange.Repair.ID != plan.ID {
			return err
		}
		if undoErr := m.finishRepair(rollback, e, current, root, p, true); undoErr != nil {
			return errors.Join(err, errors.New("retour arrière incomplet, reprenez-le dans Dépannage"))
		}
		return errors.Join(err, errors.New("état précédent rétabli"))
	}
	return nil
}

func (m *Manager) finishRepair(ctx context.Context, e Engine, s State, root *os.Root, p *tasks.Progress, undo bool) error {
	h := s.HostChange
	r := h.Repair
	if undo {
		_ = p.Step("Retour aux fichiers précédents")
	} else if err := p.Step("Suspension des relances et arrêt propre de Jeedom"); err != nil {
		return err
	}
	c, err := s.container(ctx, e)
	if err != nil || m.validateContainer(c, s) != nil || m.checkStorage(ctx, e, s) != nil || c.State.Paused || c.State.Restarting {
		return errors.New("identité ou état du conteneur incertain")
	}
	if err = m.syncPolicy(ctx, e, c, s); err != nil {
		return err
	}
	if c.State.Running {
		if err = e.Stop(ctx, c.ID); err != nil {
			return err
		}
	}
	c, err = s.container(ctx, e)
	if err != nil || m.validateContainer(c, s) != nil || c.State.Running || c.State.Restarting {
		return errors.New("arrêt non confirmé")
	}
	if err = r.apply(root, undo); err != nil {
		return errors.New("remplacement des fichiers ou des droits impossible")
	}
	if h.WasRunning {
		if err = m.CheckPort(); err != nil {
			return err
		}
		if err = e.Start(ctx, c.ID); err != nil {
			return err
		}
		if !undo {
			if err = p.Step("Vérification de la santé de Jeedom"); err != nil {
				return err
			}
			if err = m.waitHealthy(ctx, e, s); err != nil {
				return err
			}
		}
	}
	s.Mode, s.PreviousMode, s.HostChange = h.Mode, h.PreviousMode, nil
	if !undo && h.WasRunning {
		s.Recovery = Recovery{LastResult: "Réparation vérifiée"}
	}
	if err = m.syncPolicy(ctx, e, c, s); err != nil {
		return err
	}
	if err = SaveState(m.StatePath, s); err != nil {
		return err
	}
	if err = root.RemoveAll(r.dir()); err != nil {
		return p.Step("Intervention terminée, nettoyage des fichiers de secours à vérifier")
	}
	if undo {
		return p.Step("Retour arrière terminé")
	}
	return p.Step("Réparation terminée, mode de supervision conservé")
}

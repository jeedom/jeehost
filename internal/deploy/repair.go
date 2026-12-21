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
	// Only the first installation of staged files needs the input revisions.
	// An interrupted operation always resumes by undoing it.
	inputs      map[string]string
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

const configFile = "core/config/common.config.php"

var coreParts = []string{"core", "desktop", "mobile", "3rdparty", "install", "index.php", "vendor"}
var permissionPaths = []string{".", "log", "backup", "plugins", "data", "core/config", configFile}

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
		var err error
		r.Permissions, err = readPermissions(root)
		return err
	}
	if r.Action == "cache" {
		// Jeedom may write the archive as part of shutdown. Decide whether
		// there is a file to move only once the container has stopped.
		r.Files = map[string]bool{"cache.tar.gz": true}
		return nil
	}
	if err := r.stage(ctx, e, s, root, stateDir); err != nil {
		return err
	}
	names := []string{"vendor"}
	if r.Action == "core" {
		names = coreParts
	}
	r.Files = map[string]bool{}
	for _, name := range names {
		staged, err := root.Lstat(dir + "/new/" + name)
		if errors.Is(err, os.ErrNotExist) && name != "core" && name != "vendor" && name != "index.php" {
			continue
		}
		if err != nil || (name == "index.php" && !staged.Mode().IsRegular()) || (name != "index.php" && !staged.IsDir()) {
			return errors.New("copie de secours incomplète")
		}
		info, err := root.Lstat(name)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if err == nil && (info.IsDir() != staged.IsDir() || (!info.IsDir() && !info.Mode().IsRegular())) {
			return errors.New("type de fichier inattendu, intervention refusée")
		}
		r.Files[name] = err == nil
	}
	return nil
}

func (r RepairPlan) checkInputs(root *os.Root) error {
	for name, revision := range r.inputs {
		info, err := root.Lstat(name)
		if err != nil || fileRevision(info) != revision {
			return errors.New("configuration ou dépendances modifiées pendant la préparation")
		}
	}
	return nil
}

func (r *RepairPlan) stage(ctx context.Context, e Engine, s State, root *os.Root, stateDir string) error {
	dir := r.dir()
	// A Core update or a credential change during staging invalidates the copy.
	files := []string{"composer.json", "composer.lock"}
	if r.Action == "core" {
		files = append(files, configFile, "core/config/version")
	}
	r.inputs = map[string]string{}
	for _, name := range files {
		f, info, err := openRegular(root, name)
		if err != nil {
			return errors.New("fichier absent ou invalide avant préparation : " + name)
		}
		f.Close()
		r.inputs[name] = fileRevision(info)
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
		out, err := maintenanceCommand(ctx, e, id, "600s", "bash", "-c", rescueStage, "jeehost", r.Action)
		if err != nil || string(out) != "READY" {
			return errors.New("préparation impossible, vérifiez la version du Core, composer.lock, l’espace libre et l’accès aux dépôts")
		}
		return nil
	})
	if err != nil {
		return err
	}
	if err := r.checkInputs(root); err != nil {
		return err
	}
	dest, err := root.OpenFile(dir, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_DIRECTORY, 0)
	if err != nil {
		return err
	}
	defer dest.Close()
	if err := unix.Renameat(unix.AT_FDCWD, stage, int(dest.Fd()), "new"); err != nil {
		return errors.New("transfert impossible, vérifiez que Jeehost et le volume Jeedom sont sur le même système de fichiers")
	}
	return nil
}

// Inspect the same paths used by repair, even if PHP cannot run.
func readPermissions(root *os.Root) (map[string]fileMode, error) {
	modes := map[string]fileMode{}
	for _, name := range permissionPaths {
		f, err := permissionTarget(root, name)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		info, err := f.Stat()
		f.Close()
		if err != nil {
			return nil, err
		}
		st := info.Sys().(*syscall.Stat_t)
		modes[name] = fileMode{st.Uid, st.Gid, info.Mode().Perm()}
	}
	return modes, nil
}

func (mode fileMode) repaired(name string) fileMode {
	// Restore owner access without making private backups or credentials public.
	mode.UID, mode.GID = 33, 33
	if name == configFile {
		mode.Mode = 0600 | (mode.Mode & 0040)
	} else {
		mode.Mode = 0700 | (mode.Mode & 0055)
	}
	return mode
}

func permissionsOK(root *os.Root) bool {
	modes, err := readPermissions(root)
	if err != nil {
		return false
	}
	for name, mode := range modes {
		if mode != mode.repaired(name) {
			return false
		}
	}
	return true
}

func permissionTarget(root *os.Root, name string) (*os.File, error) {
	if name == configFile {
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
			mode = mode.repaired(name)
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
		if r.Action == "cache" {
			f, _, err := openRegular(root, name)
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			if err != nil {
				return err
			}
			f.Close()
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
	if err := m.checkRescueTarget(ctx, e, s, c); err != nil {
		root.RemoveAll(plan.dir())
		return err
	}
	s.HostChange = &HostChange{Mode: s.Mode, PreviousMode: s.PreviousMode, WasRunning: c.State.Running, Repair: plan}
	s.Mode = "maintenance"
	if err := SaveState(m.StatePath, s); err != nil {
		return err
	}
	if err := m.finishRepair(ctx, e, s, root, p, false); err != nil {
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
	c, err := m.checkedJeedom(ctx, e, s)
	if err != nil || c.State.Paused || c.State.Restarting {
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
	c, err = m.checkedJeedom(ctx, e, s)
	if err != nil || c.State.Running || c.State.Restarting {
		return errors.New("arrêt non confirmé")
	}
	if !undo {
		if err = r.checkInputs(root); err != nil {
			return err
		}
	}
	if err = r.apply(root, undo); err != nil {
		return errors.New("remplacement des fichiers ou des droits impossible")
	}
	if h.WasRunning && !undo {
		if err = p.Step("Redémarrage et vérification de la santé de Jeedom"); err != nil {
			return err
		}
	}
	if err = m.restoreJeedomRuntime(ctx, e, c, s, !undo); err != nil {
		return err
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

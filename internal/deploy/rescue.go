package deploy

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/jeedom/jeehost/internal/atomicfile"
	"github.com/jeedom/jeehost/internal/docker"
	"github.com/jeedom/jeehost/internal/tasks"
)

// Only allow-listed probes and outcomes cross the web/task boundary. Never
// forward PHP diagnostics, archive paths or Docker command output to the UI.
type RescueRequest struct {
	CoreVersion string `json:"core_version,omitempty"`
	Action      string `json:"action"`
	InstanceID  string `json:"instance_id"`
	ContainerID string `json:"container_id"`
	Confirm     string `json:"confirm"`
	Backup      string `json:"backup"`
	Revision    string `json:"revision"`
}

func (r RescueRequest) Validate() error {
	if !validTransitionID(r.InstanceID) || !containerIDPattern.MatchString(r.ContainerID) {
		return errors.New("installation et conteneur affichés requis")
	}
	if r.CoreVersion != "" && (r.Action != "core" || len(r.CoreVersion) > 128 || !coreVersionPattern.MatchString(r.CoreVersion)) {
		return errors.New("version de réinstallation invalide")
	}
	if r.Action == "restore" {
		if r.Confirm != "RESTAURER" || !validBackupName(r.Backup) || !digestPattern.MatchString("sha256:"+r.Revision) {
			return errors.New("choisissez une sauvegarde locale et saisissez RESTAURER")
		}
		return nil
	}
	if r.Backup != "" || r.Revision != "" {
		return errors.New("archive réservée à la restauration")
	}
	switch r.Action {
	case "diagnose":
		if r.Confirm == "" {
			return nil
		}
	case "vendor", "core", "permissions", "cache", "safe", "normal", "rollback":
		if r.Confirm == r.Action {
			return nil
		}
	}
	return errors.New("action de dépannage inconnue ou non confirmée")
}

type Diagnosis struct {
	CoreVersion      string            `json:"core_version,omitempty"`
	ImageCoreVersion string            `json:"image_core_version,omitempty"`
	CoreIssue        string            `json:"core_issue,omitempty"`
	Task             string            `json:"task"`
	InstanceID       string            `json:"instance_id"`
	ContainerID      string            `json:"container_id"`
	CheckedAt        time.Time         `json:"checked_at"`
	Checks           map[string]string `json:"checks"`
	FreeMiB          uint64            `json:"free_mib"`
}

func (m *Manager) diagnosisPath() string {
	return filepath.Join(filepath.Dir(m.StatePath), "diagnosis.json")
}
func (m *Manager) LastDiagnosis() *Diagnosis {
	var d Diagnosis
	s, err := LoadState(m.StatePath)
	if err != nil || atomicfile.ReadJSON(m.diagnosisPath(), &d) != nil || d.InstanceID != s.ID || d.ContainerID != s.ContainerID {
		return nil
	}
	return &d
}

//go:embed rescue/probe.php
var rescueProbe string

//go:embed rescue/stage.sh
var rescueStage string

func rescuePHP(ctx context.Context, e Engine, id, operation string) ([]byte, error) {
	return maintenanceCommand(ctx, e, id, "600s", "php", "-d", "display_errors=0", "-r", strings.TrimPrefix(rescueProbe, "<?php"), "--", operation)
}

// The normal entrypoint can fail before Supervisor starts. A short-lived
// helper uses the exact local image, no database, devices, host network or
// privileges. The only writable mount is a newly created staging directory.
func rescueHelper(ctx context.Context, e Engine, s State, stage, source string, online bool, run func(string) error) (result error) {
	token, err := newID()
	if err != nil {
		return err
	}
	var spec docker.Create
	spec.Image = s.ImageID
	spec.Labels = labels(s.ID, "rescue")
	spec.Entrypoint = []string{"/bin/bash", "-c"}
	spec.Cmd = []string{`trap "exit 0" TERM; sleep 660 & wait`}
	spec.HostConfig.AutoRemove = true
	spec.User = "www-data"
	spec.Healthcheck = &docker.Healthcheck{Test: []string{"NONE"}}
	spec.HostConfig.LogConfig = docker.DefaultLogConfig()
	spec.HostConfig.NetworkMode = "none"
	if online {
		spec.HostConfig.NetworkMode = "bridge"
	}
	spec.HostConfig.SecurityOpt = []string{"no-new-privileges:true"}
	spec.HostConfig.Mounts = []docker.VolumeMount{{Type: "volume", Source: s.Resources.HTML, Target: "/var/www/html", ReadOnly: true, VolumeOptions: &docker.VolumeOptions{NoCopy: true}}}
	if stage != "" {
		spec.HostConfig.Mounts = append(spec.HostConfig.Mounts, docker.VolumeMount{Type: "bind", Source: stage, Target: "/repair"})
	}
	if source != "" {
		spec.HostConfig.Mounts = append(spec.HostConfig.Mounts, docker.VolumeMount{Type: "bind", Source: source, Target: "/jeehost-core", ReadOnly: true})
	}
	id, err := e.CreateContainer(ctx, "jeehost-rescue-"+token, spec)
	if err != nil || !containerIDPattern.MatchString(id) {
		return errors.New("création du conteneur de secours impossible")
	}
	started := false
	defer func() {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
		defer cancel()
		var err error
		if started {
			err = e.Stop(cleanup, id) // Docker removes it on exit, including after a host crash.
		} else {
			err = e.RemoveContainer(cleanup, id)
		}
		if err != nil && !errors.Is(err, docker.ErrNotFound) {
			result = errors.Join(result, errors.New("nettoyage du conteneur de secours à vérifier"))
		}
	}()
	if err = e.Start(ctx, id); err != nil {
		return errors.New("démarrage du conteneur de secours impossible")
	}
	started = true
	return run(id)
}

func (m *Manager) diagnose(ctx context.Context, e Engine, s State, c docker.Container, root *os.Root, p *tasks.Progress) error {
	if err := p.Step("Contrôle du stockage et de l’installation Jeedom"); err != nil {
		return err
	}
	d := Diagnosis{Task: p.ID(), InstanceID: s.ID, ContainerID: c.ID, CheckedAt: m.Now(), Checks: map[string]string{}}
	for _, key := range []string{"disk", "core", "vendor", "permissions", "database", "tables", "http", "cron", "plugins", "image"} {
		d.Checks[key] = "unknown"
	}
	var fs syscall.Statfs_t
	if syscall.Statfs(root.Name(), &fs) == nil && fs.Blocks > 0 {
		d.FreeMiB = fs.Bavail * uint64(fs.Bsize) >> 20
		d.Checks["disk"] = "ok"
		if m.CheckSpace(root.Name()) != nil || fs.Bavail <= fs.Blocks/10 || (fs.Files > 0 && fs.Ffree == 0) {
			d.Checks["disk"] = "error"
		}
	}
	d.Checks["permissions"] = "ok"
	if !permissionsOK(root) {
		d.Checks["permissions"] = "error"
	}
	d.Checks["container"] = "stopped"
	if c.State.Running {
		d.Checks["container"] = "ok"
		if c.State.Health.Status != "healthy" {
			d.Checks["container"] = "error"
		}
	}
	read := func(id, scope string, keys ...string) error {
		out, err := rescuePHP(ctx, e, id, scope)
		var checks map[string]string
		if err != nil || json.Unmarshal(out, &checks) != nil {
			return errors.New("sonde indisponible")
		}
		if scope == "files" {
			if v := checks["image_core_version"]; len(v) <= 128 && coreVersionPattern.MatchString(v) {
				d.ImageCoreVersion = v
			}
			switch checks["core_issue"] {
			case "composer", "config", "version":
				d.CoreIssue = checks["core_issue"]
			}
		}
		for _, key := range keys {
			switch checks[key] {
			case "version", "composer":
				if key == "image" && d.ImageCoreVersion != "" {
					d.Checks[key] = checks[key]
				}
			case "ok", "error", "safe", "different":
				d.Checks[key] = checks[key]
			}
		}
		return nil
	}
	if err := rescueHelper(ctx, e, s, "", "", false, func(id string) error { return read(id, "files", "core", "vendor", "image") }); err != nil {
		if err = p.Step("Contrôle hors ligne incomplet, vérifiez l’image locale et Docker"); err != nil {
			return err
		}
	}
	d.CoreVersion, _ = readCoreVersion(root)
	if d.CoreVersion == "" {
		d.CoreIssue = "version"
		d.Checks["core"] = "error"
	}
	if c.State.Running && !c.State.Restarting && !c.State.Paused {
		if err := p.Step("Test HTTP local, cron et contrôle rapide des tables MariaDB"); err != nil {
			return err
		}
		if err := read(c.ID, "services", "http", "cron", "database", "tables", "plugins"); err != nil {
			if err = p.Step("Sondes de services indisponibles"); err != nil {
				return err
			}
		}
	}
	if err := atomicfile.WriteJSON(m.diagnosisPath(), d); err != nil {
		return err
	}
	return p.Step("Diagnostic terminé, consultez le détail dans Dépannage")
}

func (m *Manager) RescueWork(r RescueRequest) tasks.Work {
	return func(ctx context.Context, p *tasks.Progress) error {
		if err := r.Validate(); err != nil {
			return err
		}
		if m.Reason != "" {
			return errors.New(m.Reason)
		}
		s, err := LoadState(m.StatePath)
		if err != nil || s.ID != r.InstanceID || s.ContainerID != r.ContainerID || s.Phase != "ready" || s.PendingStop || s.ImageChange != nil || s.Reset != nil {
			return errors.New("installation modifiée ou indisponible, actualisez la page")
		}
		if (s.HostChange != nil && (s.HostChange.Repair == nil || r.Action != "rollback")) || (s.HostChange == nil && r.Action == "rollback") {
			return errors.New("vérifiez la maintenance en attente avant de continuer")
		}
		e, _, err := m.connectEngine(ctx)
		if err != nil {
			return err
		}
		defer e.Close()
		c, err := m.checkedJeedom(ctx, e, s)
		if err != nil {
			return err
		}
		if r.Action != "diagnose" {
			if c.State.Paused || c.State.Restarting {
				return errors.New("attendez la stabilisation du conteneur")
			}
			if err := requireIdle(ctx, e, c); err != nil {
				return err
			}
			if err := os.Remove(m.diagnosisPath()); err != nil && !errors.Is(err, os.ErrNotExist) {
				return errors.New("impossible d’invalider le diagnostic précédent")
			}
			if r.Action == "restore" {
				return m.replaceImageWork(replacementOptions{local: true, force: true, strategy: ImageRestore, instanceID: s.ID, archive: &r})(ctx, p)
			}
		}
		root, err := m.localDataWith(ctx, &observedJeedom{engine: e, container: &c})
		if err != nil {
			return err
		}
		defer root.Close()
		if r.Action == "diagnose" {
			return m.diagnose(ctx, e, s, c, root, p)
		}
		return m.repair(ctx, e, s, c, root, p, r)
	}
}

func requireIdle(ctx context.Context, e Engine, c docker.Container) error {
	if c.State.Running {
		out, err := rescuePHP(ctx, e, c.ID, "idle")
		if err != nil || string(out) != "IDLE" {
			return errors.New("opération Jeedom en cours ou état indéterminé, intervention refusée")
		}
	}
	return nil
}

// Staging and backup verification can take minutes. Recheck the target before
// interrupting Jeedom and refuse a restart or maintenance begun in the meantime.
func (m *Manager) checkRescueTarget(ctx context.Context, e Engine, s State, initial docker.Container) error {
	c, err := m.checkedJeedom(ctx, e, s)
	if err != nil || c.State.Running != initial.State.Running || !c.State.StartedAt.Equal(initial.State.StartedAt) || c.State.Paused || c.State.Restarting {
		return errors.New("installation modifiée pendant la préparation")
	}
	return requireIdle(ctx, e, c)
}

package deploy

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jeedom/jeego/internal/docker"
	"github.com/jeedom/jeego/internal/tasks"
)

// The old identity remains in State until the new instance is healthy. Fresh
// volume labels distinguish the new data from a DELETE whose response was lost.
type ResetPlan struct {
	Confirmed    bool   `json:"confirmed"`
	Phase        string `json:"phase"`
	InstanceID   string `json:"instance_id"`
	ContainerID  string `json:"container_id,omitempty"`
	Mode         string `json:"mode"`
	PreviousMode string `json:"previous_mode,omitempty"`
	WasRunning   bool   `json:"was_running"`
}

type ResetRequest struct {
	Confirm    string `json:"confirm"`
	Resume     bool   `json:"resume"`
	InstanceID string `json:"instance_id"`
}

func (r ResetRequest) Validate() error {
	if (r.Resume && r.Confirm != "") || (!r.Resume && r.Confirm != "RESET") {
		return errors.New("reset destructif : fichiers, plugins, configuration Jeedom, sauvegardes locales et SQL seront effacés sans sauvegarde automatique ; confirmez avec RESET, ou utilisez --resume pour un reset déjà confirmé")
	}
	return nil
}

func (s State) validateReset() error {
	r := s.Reset
	id, err := hex.DecodeString(r.InstanceID)
	validPhase := r.Phase == "prepared" || r.Phase == "removing-container" || r.Phase == "removing-html" || r.Phase == "removing-sql" || r.Phase == "creating" || r.Phase == "created" || r.Phase == "started" || r.Phase == "stopping"
	if !r.Confirmed || !validPhase || err != nil || len(id) != 16 || r.InstanceID == s.ID || s.Mode != "maintenance" || s.Phase != "ready" || s.ImageChange != nil || s.HostChange != nil || s.PendingStop || (r.Mode != "auto" && r.Mode != "manual" && r.Mode != "maintenance") || (r.PreviousMode != "" && r.PreviousMode != "auto" && r.PreviousMode != "manual") {
		return errors.New("intention de reset invalide ; aucune suppression autorisée")
	}
	if (r.ContainerID != "" && !containerIDPattern.MatchString(r.ContainerID)) || ((r.Phase == "created" || r.Phase == "started" || r.Phase == "stopping") && r.ContainerID == "") {
		return errors.New("identité du nouveau conteneur de reset invalide")
	}
	return nil
}

func resetState(s State) State {
	s.ID, s.ContainerID = s.Reset.InstanceID, s.Reset.ContainerID
	s.Reset = nil
	return s
}

// Also detect a bind mount exposing a volume's data or one of its parents.
func storageShared(mount docker.Mount, volume docker.Volume) bool {
	if mount.Name == volume.Name {
		return true
	}
	if volume.Mountpoint == "" || mount.Source == "" || !filepath.IsAbs(mount.Source) {
		return false
	}
	a, b := filepath.Clean(mount.Source), filepath.Clean(volume.Mountpoint)
	return a == b || strings.HasPrefix(a, b+"/") || strings.HasPrefix(b, strings.TrimSuffix(a, "/")+"/")
}

func validateResetVolume(v docker.Volume, id, name string) error {
	if v.Name != name || !owned(v.Labels, id, volumeRole(name)) || v.Driver != "local" || len(v.Options) != 0 {
		return conflict("volume", name)
	}
	return nil
}

// Missing volumes are accepted only for a recorded deletion/recreation phase.
func (m *Manager) resetStorage(ctx context.Context, e Engine, id, allowedContainer string, allowMissing bool) error {
	all, err := e.Containers(ctx)
	if err != nil {
		return err
	}
	for _, name := range []string{HTMLVolume, SQLVolume} {
		v, err := e.Volume(ctx, name)
		if errors.Is(err, docker.ErrNotFound) && allowMissing {
			v = docker.Volume{Name: name}
		} else if err != nil {
			return err
		} else if err = validateResetVolume(v, id, name); err != nil {
			return err
		}
		for _, c := range all {
			if c.ID == allowedContainer && allowedContainer != "" {
				continue
			}
			for _, mount := range c.Mounts {
				if storageShared(mount, v) {
					return errors.New("stockage Jeedom partagé avec un autre conteneur ; reset refusé")
				}
			}
		}
	}
	return nil
}

func (m *Manager) ResetRun(ctx context.Context, request ResetRequest) (tasks.Task, error) {
	if err := request.Validate(); err != nil {
		return tasks.Task{}, err
	}
	if err := m.Tasks.Recover(); err != nil {
		return tasks.Task{}, err
	}
	return m.Tasks.Run(ctx, "jeedom-reset", m.ResetWork(request))
}

// Called once at service startup. Failures stay visible and require an explicit
// retry; observation never repeatedly launches a destructive operation.
func (m *Manager) ResumeReset(ctx context.Context) error {
	if m.Reason != "" {
		return nil
	}
	_, err := m.Tasks.StartWhen(ctx, "jeedom-reset", func() (bool, error) {
		s, err := LoadState(m.StatePath)
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return err == nil && s.Reset != nil, err
	}, m.ResetWork(ResetRequest{Resume: true}))
	return err
}

func (m *Manager) ResetWork(request ResetRequest) tasks.Work {
	return func(ctx context.Context, p *tasks.Progress) error {
		if err := request.Validate(); err != nil {
			return err
		}
		if m.Reason != "" {
			return errors.New(m.Reason)
		}
		ctx, cancel := context.WithTimeout(ctx, 45*time.Minute)
		defer cancel()
		s, err := LoadState(m.StatePath)
		if err != nil {
			return err
		}
		if request.InstanceID != "" && request.InstanceID != s.ID {
			return errors.New("instance modifiée depuis la confirmation ; actualisez la page")
		}
		if s.Phase != "ready" || s.ImageChange != nil || s.HostChange != nil || s.PendingStop {
			return errors.New("terminez l'installation, l'arrêt ou la maintenance avant le reset")
		}
		if request.Resume && s.Reset == nil {
			return errors.New("aucun reset confirmé à reprendre")
		}
		e, err := m.Engine()
		if err != nil {
			return err
		}
		defer e.Close()
		version, err := e.Negotiate(ctx)
		if err != nil {
			return err
		}
		if version.Arch != m.Arch {
			return errors.New("architecture Docker différente de Jeego")
		}
		// Local inspect by the *active pinned digest*, never resolve/pull a tag.
		image, err := e.InspectImage(ctx, s.PinnedImage)
		if err != nil {
			return fmt.Errorf("image active locale inaccessible ; aucune suppression : %w", err)
		}
		if image.ID != s.ImageID || image.Os != "linux" || image.Architecture != m.Arch || len(image.Config.Healthcheck.Test) == 0 || image.Config.Healthcheck.Test[0] == "NONE" {
			return errors.New("image active locale incompatible ou modifiée ; reset refusé")
		}
		if s.Reset == nil {
			c, err := e.Container(ctx, ContainerName)
			if err != nil {
				return err
			}
			if err = m.validateContainer(c, s); err != nil {
				return err
			}
			if c.State.Paused || c.State.Restarting {
				return errors.New("conteneur en pause ou en relance ; reset refusé")
			}
			if err = m.resetStorage(ctx, e, s.ID, c.ID, false); err != nil {
				return err
			}
			id, err := newID()
			if err != nil {
				return err
			}
			s.Reset = &ResetPlan{Confirmed: true, Phase: "prepared", InstanceID: id, Mode: s.Mode, PreviousMode: s.PreviousMode, WasRunning: c.State.Running || (s.Mode == "auto" && s.Desired == "running")}
			s.Mode = "maintenance"
			if err = SaveState(m.StatePath, s); err != nil {
				return err
			}
		}
		r := s.Reset
		advance := func(phase string) error {
			r.Phase = phase
			return SaveState(m.StatePath, s)
		}
		if err = p.Step("Reset confirmé enregistré ; image conservée : " + s.PinnedImage); err != nil {
			return err
		}
		if r.Phase == "prepared" || r.Phase == "removing-container" {
			c, err := e.Container(ctx, ContainerName)
			if errors.Is(err, docker.ErrNotFound) && r.Phase == "removing-container" {
				// DELETE completed before its result could be committed.
			} else {
				if err != nil {
					return err
				}
				if err = m.validateContainer(c, s); err != nil {
					return err
				}
				if err = m.resetStorage(ctx, e, s.ID, c.ID, false); err != nil {
					return err
				}
				if c.State.Paused {
					return errors.New("conteneur en pause ; arrêt propre impossible")
				}
				if err = m.syncPolicy(ctx, e, c, s); err != nil {
					return err
				}
				if err = p.Step("Arrêt propre de Jeedom et MariaDB avant effacement"); err != nil {
					return err
				}
				if c.State.Running || c.State.Restarting {
					if err = e.Stop(ctx, c.ID); err != nil {
						return err
					}
				}
				c, err = e.Container(ctx, ContainerName)
				if err != nil {
					return err
				}
				if err = m.validateContainer(c, s); err != nil {
					return err
				}
				if c.State.Running || c.State.Restarting {
					return errors.New("arrêt non confirmé ; aucune suppression")
				}
				if err = advance("removing-container"); err != nil {
					return err
				}
				if err = e.RemoveContainer(ctx, c.ID); err != nil {
					return err
				}
			}
			if err = advance("removing-html"); err != nil {
				return err
			}
		}
		for _, step := range []struct{ phase, volume, next string }{{"removing-html", HTMLVolume, "removing-sql"}, {"removing-sql", SQLVolume, "creating"}} {
			if r.Phase != step.phase {
				continue
			}
			if _, err = e.Container(ctx, ContainerName); !errors.Is(err, docker.ErrNotFound) {
				return errors.New("conteneur présent ou contrôle impossible ; effacement des volumes refusé")
			}
			if err = m.resetStorage(ctx, e, s.ID, "", true); err != nil {
				return err
			}
			if err = p.Step("Effacement du volume reconnu : " + step.volume); err != nil {
				return err
			}
			v, inspectErr := e.Volume(ctx, step.volume)
			if inspectErr == nil {
				if err = validateResetVolume(v, s.ID, step.volume); err != nil {
					return err
				}
				if err = e.RemoveVolume(ctx, step.volume); err != nil {
					return err
				}
			} else if !errors.Is(inspectErr, docker.ErrNotFound) {
				return inspectErr
			}
			if err = advance(step.next); err != nil {
				return err
			}
		}
		candidate := resetState(s)
		if r.Phase == "creating" {
			if err = m.resetStorage(ctx, e, candidate.ID, "", true); err != nil {
				// A previously created candidate may already reference its volumes.
				c, lookup := e.Container(ctx, ContainerName)
				if lookup != nil || m.validateContainer(c, candidate) != nil {
					return err
				}
				if err = m.resetStorage(ctx, e, candidate.ID, c.ID, false); err != nil {
					return err
				}
			}
			for _, name := range []string{HTMLVolume, SQLVolume} {
				v, err := e.Volume(ctx, name)
				if errors.Is(err, docker.ErrNotFound) {
					if err = e.CreateVolume(ctx, name, labels(candidate.ID, volumeRole(name))); err != nil {
						return err
					}
					v, err = e.Volume(ctx, name)
				}
				if err != nil {
					return err
				}
				if err = validateResetVolume(v, candidate.ID, name); err != nil {
					return err
				}
			}
			c, err := e.Container(ctx, ContainerName)
			if errors.Is(err, docker.ErrNotFound) {
				if err = p.Step("Création d'un Jeedom vierge avec la même image locale"); err != nil {
					return err
				}
				id, err := e.CreateContainer(ctx, ContainerName, m.spec(candidate))
				if err != nil {
					return err
				}
				r.ContainerID = id
				c, err = e.Container(ctx, ContainerName)
			}
			if err != nil {
				return err
			}
			candidate = resetState(s)
			if err = m.validateContainer(c, candidate); err != nil {
				return err
			}
			r.ContainerID = c.ID
			if err = advance("created"); err != nil {
				return err
			}
			candidate = resetState(s)
		}
		if err = m.resetStorage(ctx, e, candidate.ID, candidate.ContainerID, false); err != nil {
			return err
		}
		c, err := e.Container(ctx, ContainerName)
		if err != nil {
			return err
		}
		if err = m.validateContainer(c, candidate); err != nil {
			return err
		}
		if c.State.Paused || c.State.Restarting {
			return errors.New("nouveau conteneur en pause ou en relance ; maintenance conservée")
		}
		if r.Phase != "stopping" {
			if err = m.syncPolicy(ctx, e, c, candidate); err != nil {
				return err
			}
			if !c.State.Running {
				if err = m.CheckPort(); err != nil {
					return err
				}
				if err = advance("started"); err != nil {
					return err
				}
				if err = e.Start(ctx, c.ID); err != nil {
					return err
				}
			}
			if err = p.Step("Initialisation vierge de Jeedom et SQL ; attente de la santé"); err != nil {
				return err
			}
			if err = m.waitHealthy(ctx, e, candidate); err != nil {
				return err
			}
			if !r.WasRunning {
				if err = advance("stopping"); err != nil {
					return err
				}
			}
		}
		if r.Phase == "stopping" {
			if err = e.Stop(ctx, c.ID); err != nil {
				return err
			}
			c, err = e.Container(ctx, ContainerName)
			if err != nil {
				return err
			}
			if err = m.validateContainer(c, candidate); err != nil {
				return err
			}
			if c.State.Running || c.State.Restarting {
				return errors.New("arrêt de la nouvelle instance non confirmé ; maintenance conservée")
			}
		}
		candidate.Mode, candidate.PreviousMode = r.Mode, r.PreviousMode
		now := m.Now()
		candidate.InstalledAt = &now
		candidate.Recovery = Recovery{GraceUntil: now.Add(time.Duration(s.Settings.HealthTimeout) * time.Second), LastResult: "Reset terminé ; Jeedom vierge, image et mode conservés"}
		if err = SaveState(m.StatePath, candidate); err != nil {
			return err
		}
		if err = m.seedBoot(candidate); err != nil {
			return err
		}
		if err = m.syncPolicy(ctx, e, c, candidate); err != nil {
			return err
		}
		return p.Step(candidate.Recovery.LastResult)
	}
}

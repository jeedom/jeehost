package deploy

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/jeedom/jeehost/internal/docker"
	"github.com/jeedom/jeehost/internal/tasks"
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

func (s State) validateVolume(v docker.Volume, name string) error {
	if v.Name != name || !owned(v.Labels, s.ID, s.Resources.volumeRole(name)) || v.Driver != "local" || len(v.Options) != 0 {
		return conflict("volume", name)
	}
	return nil
}

// Missing volumes are accepted only for a recorded deletion/recreation phase.
func (m *Manager) resetStorage(ctx context.Context, e Engine, s State, allowMissing bool) error {
	for _, name := range []string{s.Resources.HTML, s.Resources.SQL} {
		v, err := e.Volume(ctx, name)
		if errors.Is(err, docker.ErrNotFound) && allowMissing {
			continue
		} else if err != nil {
			return err
		} else if err = s.validateVolume(v, name); err != nil {
			return err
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
		e, version, err := m.connectEngine(ctx)
		if err != nil {
			return err
		}
		defer e.Close()
		if version.Arch != m.Arch {
			return errors.New("architecture Docker différente de Jeehost")
		}
		// Local inspect by the *active pinned digest*, never resolve/pull a tag.
		image, err := e.InspectImage(ctx, s.localImageReference())
		if err != nil {
			return fmt.Errorf("image active locale inaccessible ; aucune suppression : %w", err)
		}
		if image.ID != s.ImageID || image.Os != "linux" || image.Architecture != m.Arch || !hasHealthcheck(image) {
			return errors.New("image active locale incompatible ou modifiée ; reset refusé")
		}
		if s.Reset == nil {
			c, err := s.container(ctx, e)
			if err != nil {
				return err
			}
			if err = m.validateContainer(c, s); err != nil {
				return err
			}
			if c.State.Paused || c.State.Restarting {
				return errors.New("conteneur en pause ou en relance ; reset refusé")
			}
			if err = m.resetStorage(ctx, e, s, false); err != nil {
				return err
			}
			id, err := newID()
			if err != nil {
				return err
			}
			s.Resources.Container = strings.TrimPrefix(c.Name, "/")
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
			err = m.stopAndRemoveJeedom(ctx, e, s, jeedomRemoval{
				resumed:    r.Phase == "removing-container",
				storage:    func() error { return m.resetStorage(ctx, e, s, false) },
				step:       "Arrêt propre de Jeedom et MariaDB avant effacement",
				notStopped: "arrêt non confirmé ; aucune suppression",
				removing:   func() error { return advance("removing-container") },
			}, p)
			if err != nil {
				return err
			}
			if err = advance("removing-html"); err != nil {
				return err
			}
		}
		err = m.removeJeedomVolumes(ctx, e, jeedomVolumesRemoval{
			state:   s,
			phase:   &r.Phase,
			save:    func() error { return SaveState(m.StatePath, s) },
			step:    "Effacement du volume reconnu : ",
			refused: "conteneur présent ou contrôle impossible ; effacement des volumes refusé",
		}, p)
		if err != nil {
			return err
		}
		candidate := resetState(s)
		if r.Phase == "creating" {
			if err = m.resetStorage(ctx, e, candidate, true); err != nil {
				return err
			}
			if err = ensureJeedomVolumes(ctx, e, candidate, true); err != nil {
				return err
			}
			c, err := candidate.container(ctx, e)
			if errors.Is(err, docker.ErrNotFound) {
				if err = p.Step("Création d'un Jeedom vierge avec la même image locale"); err != nil {
					return err
				}
				id, err := m.createJeedom(ctx, e, candidate)
				if err != nil {
					return err
				}
				r.ContainerID = id
				c, err = candidate.container(ctx, e)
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
		if err = m.resetStorage(ctx, e, candidate, false); err != nil {
			return err
		}
		c, err := candidate.container(ctx, e)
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
			c, err = candidate.container(ctx, e)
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

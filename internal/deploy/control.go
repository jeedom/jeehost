package deploy

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"time"

	"github.com/jeedom/jeego/internal/docker"
	"github.com/jeedom/jeego/internal/tasks"
)

const DockerRetries = 3

func ValidateAction(action, mode string) error {
	if action == "mode" {
		if mode == "auto" || mode == "manual" || mode == "maintenance" || mode == "resume" {
			return nil
		}
		return errors.New("mode attendu : auto, manual, maintenance ou resume")
	}
	if mode == "" && (action == "start" || action == "stop" || action == "restart" || action == "retry" || action == "docker-start") {
		return nil
	}
	return errors.New("action Jeedom inconnue")
}

func restartPolicy(s State) docker.RestartPolicy {
	if s.Mode == "auto" && s.Desired == "running" && !s.Recovery.Suspended {
		return docker.RestartPolicy{Name: "on-failure", MaximumRetryCount: DockerRetries}
	}
	return docker.RestartPolicy{Name: "no"}
}

func (m *Manager) syncPolicy(ctx context.Context, engine Engine, c docker.Container, s State) error {
	p := restartPolicy(s)
	if c.HostConfig.RestartPolicy == p {
		return nil
	}
	return engine.SetRestartPolicy(ctx, c.ID, p)
}

// Check storage again before every start/restart, including explicit actions.
func (m *Manager) checkStorage(ctx context.Context, engine Engine, s State) error {
	volumes := []docker.Volume{}
	for _, name := range []string{HTMLVolume, SQLVolume} {
		v, err := engine.Volume(ctx, name)
		if err != nil {
			return fmt.Errorf("stockage %s inaccessible ; démarrage refusé : %w", name, err)
		}
		if !owned(v.Labels, s.ID, volumeRole(name)) || v.Name != name || v.Driver != "local" || len(v.Options) != 0 {
			return conflict("volume", name)
		}
		volumes = append(volumes, v)
	}
	all, err := engine.Containers(ctx)
	if err != nil {
		return err
	}
	for _, c := range all {
		if c.ID == s.ContainerID {
			continue
		}
		if m.knownMQTTConsumer(ctx, engine, c, s) {
			continue
		}
		for _, v := range c.Mounts {
			for _, volume := range volumes {
				if storageShared(v, volume) {
					return errors.New("stockage Jeedom partagé avec un autre conteneur ; démarrage refusé")
				}
			}
		}
	}
	return nil
}

func (m *Manager) Action(ctx context.Context, action, mode string) (tasks.Task, error) {
	if err := ValidateAction(action, mode); err != nil {
		return tasks.Task{}, err
	}
	if err := m.Tasks.Recover(); err != nil {
		return tasks.Task{}, err
	}
	return m.Tasks.Run(ctx, "jeedom-"+action, m.ActionWork(action, mode))
}

func (m *Manager) ActionWork(action, mode string) tasks.Work {
	return func(ctx context.Context, p *tasks.Progress) (result error) {
		if err := ValidateAction(action, mode); err != nil {
			return err
		}
		if m.Reason != "" {
			return errors.New(m.Reason)
		}
		if action == "docker-start" {
			if err := p.Step("Démarrage explicite du service Docker ; aucune réinstallation"); err != nil {
				return err
			}
			ctx, cancel := context.WithTimeout(ctx, time.Minute)
			defer cancel()
			return m.StartDocker(ctx)
		}
		s, err := LoadState(m.StatePath)
		if err != nil {
			return err
		}
		if s.Phase != "ready" {
			return errors.New("installation incomplète ; utilisez d'abord Vérifier / reprendre l'installation")
		}
		if s.ImageChange != nil || s.HostChange != nil || s.Reset != nil {
			return errors.New("opération en attente ; reprenez d'abord le reset ou la maintenance image/hôte")
		}
		ctx, cancel := context.WithTimeout(ctx, time.Duration(s.Settings.HealthTimeout)*time.Second+3*time.Minute)
		defer cancel()
		stopAttempted := false
		if action == "stop" || action == "mode" {
			if err = m.recordIntent(&s, action, mode); err != nil {
				return err
			}
		}
		if action == "stop" {
			defer func() {
				if result != nil {
					s.Recovery.Suspended = stopAttempted
					s.Recovery.LastResult = "Arrêt demandé, à vérifier : " + result.Error()
					result = errors.Join(result, SaveState(m.StatePath, s))
				}
			}()
		}
		engine, err := m.Engine()
		if err != nil {
			return err
		}
		defer engine.Close()
		if _, err = engine.Negotiate(ctx); err != nil {
			return err
		}
		c, err := engine.Container(ctx, ContainerName)
		if err != nil {
			return err
		}
		if err = m.validateContainer(c, s); err != nil {
			return err
		}
		switch action {
		case "mode":
			if err = m.syncPolicy(ctx, engine, c, s); err != nil {
				return err
			}
			return p.Step("Mode enregistré : " + s.Mode + " ; état souhaité conservé : " + s.Desired)
		case "stop":
			if err = p.Step("Arrêt volontaire enregistré ; désactivation des relances Docker"); err != nil {
				return err
			}
			if err = m.syncPolicy(ctx, engine, c, s); err != nil {
				return err
			}
			if c.State.Running || c.State.Restarting {
				stopAttempted = true
				if err = engine.Stop(ctx, c.ID); err != nil {
					return err
				}
			}
			s.PendingStop = false
			s.Recovery.LastResult = "Arrêt volontaire terminé"
			if err = SaveState(m.StatePath, s); err != nil {
				return err
			}
			return p.Step(s.Recovery.LastResult)
		case "retry":
			if s.Mode != "auto" || s.Desired != "running" {
				return errors.New("réessai réservé au mode auto avec Jeedom souhaité démarré ; utilisez Démarrer pour lever un arrêt volontaire")
			}
		}
		if c.State.Paused || c.State.Restarting {
			return errors.New("conteneur en pause ou déjà en cours de relance ; aucune action concurrente")
		}
		if err = m.checkStorage(ctx, engine, s); err != nil {
			return err
		}
		if !c.State.Running {
			if err = m.CheckPort(); err != nil {
				return err
			}
		}
		s.Desired, s.PendingStop = "running", false
		s.Recovery = Recovery{GraceUntil: m.Now().Add(time.Duration(s.Settings.HealthTimeout) * time.Second)}
		if err = SaveState(m.StatePath, s); err != nil {
			return err
		}
		if err = m.syncPolicy(ctx, engine, c, s); err != nil {
			return err
		}
		if err = p.Step("Demande enregistrée : " + action + " ; période de grâce activée"); err != nil {
			return err
		}
		if !c.State.Running {
			err = engine.Start(ctx, c.ID)
		} else if action == "restart" || (action == "retry" && c.State.Health.Status != "healthy") {
			err = engine.Restart(ctx, c.ID)
		}
		if err == nil {
			err = m.waitHealthy(ctx, engine, s)
		}
		if err != nil {
			s.Recovery.LastResult = "Échec : " + err.Error()
			return errors.Join(err, SaveState(m.StatePath, s))
		}
		s.Recovery.LastResult = "Jeedom sain après " + action
		if err = SaveState(m.StatePath, s); err != nil {
			return err
		}
		return p.Step(s.Recovery.LastResult)
	}
}

// Persist intent even when the engine is temporarily unavailable. Reconciliation
// applies its policy when Docker returns, without silently re-enabling auto.
func (m *Manager) recordIntent(s *State, action, mode string) error {
	if action == "stop" {
		s.Desired, s.PendingStop, s.Recovery = "stopped", true, Recovery{}
	} else {
		if mode == "resume" {
			if s.Mode != "maintenance" || s.PreviousMode == "" {
				return errors.New("aucun mode précédent à rétablir")
			}
			mode = s.PreviousMode
		}
		if mode == "maintenance" && s.Mode != "maintenance" {
			s.PreviousMode = s.Mode
		}
		if mode != "maintenance" {
			s.PreviousMode = ""
		}
		s.Mode = mode
		s.Recovery.Failures, s.Recovery.FailureSince, s.Recovery.HealthySince = 0, time.Time{}, time.Time{}
	}
	return SaveState(m.StatePath, *s)
}

func (m *Manager) waitHealthy(ctx context.Context, engine Engine, s State) error {
	ctx, cancel := context.WithTimeout(ctx, time.Duration(s.Settings.HealthTimeout)*time.Second)
	defer cancel()
	for {
		c, err := engine.Container(ctx, ContainerName)
		if err != nil {
			return err
		}
		if err = m.validateContainer(c, s); err != nil {
			return err
		}
		if c.State.Running && !c.State.Restarting && c.State.Health.Status == "healthy" {
			return nil
		}
		if !c.State.Running && !c.State.Restarting {
			return errors.New("Jeedom s'est arrêté ; données conservées")
		}
		select {
		case <-ctx.Done():
			return errors.New("Jeedom n'est pas devenu sain dans le délai prévu ; données conservées")
		case <-time.After(m.PollInterval):
		}
	}
}

func startDocker(ctx context.Context) error {
	if err := exec.CommandContext(ctx, "systemctl", "start", "docker.service").Run(); err != nil {
		return errors.New("démarrage Docker en échec ; consultez journalctl -u docker.service")
	}
	return nil
}

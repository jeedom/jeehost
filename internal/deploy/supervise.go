package deploy

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"time"

	"github.com/jeedom/jeehost/internal/docker"
	"github.com/jeedom/jeehost/internal/lock"
	"github.com/jeedom/jeehost/internal/tasks"
)

const (
	ObservationInterval = 10 * time.Second
	ConfirmationSamples = 3
	ConfirmationDelay   = 20 * time.Second
	MaxAttempts         = 3
	StablePeriod        = 10 * time.Minute
)

// Tick never waits for a recovery: the task runs independently of observation,
// the HTTP server and the watchdog. The condition and action share one lock.
func (m *Manager) Tick(ctx context.Context) (result error) {
	defer func() { m.recordSupervision(result) }()
	if m.Reason != "" {
		return nil
	}
	// Renew cloned installation credentials before ordinary boot/recovery work.
	if pending, err := m.rotateAPIOnBoot(ctx); pending || err != nil {
		return err
	}
	bootPending := false
	task, err := m.Tasks.StartWhen(ctx, "jeedom-boot", func() (bool, error) {
		due, pending, err := m.bootDue(ctx)
		bootPending = pending
		return due, err
	}, m.bootWork())
	if errors.Is(err, lock.ErrBusy) {
		return nil
	}
	if err != nil || task.ID != "" || bootPending {
		return err
	}
	_, err = m.Tasks.StartWhen(ctx, "jeedom-recover", func() (bool, error) { return m.recoveryDue(ctx) }, m.recoverWork())
	if errors.Is(err, lock.ErrBusy) {
		return nil
	}
	return err
}

func (m *Manager) recoveryDue(ctx context.Context) (bool, error) {
	s, err := LoadState(m.StatePath)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if s.Phase != "ready" || s.ImageChange != nil || s.HostChange != nil || s.Reset != nil {
		return false, nil
	}
	before := s.Recovery
	save := func(due bool) (bool, error) {
		if s.Recovery != before {
			return due, SaveState(m.StatePath, s)
		}
		return due, nil
	}
	blocked := func(reason string) (bool, error) {
		s.Recovery.Failures = 0
		s.Recovery.FailureSince = time.Time{}
		s.Recovery.HealthySince = time.Time{}
		s.Recovery.Reason = reason
		due, err := save(false)
		if err == nil && reason != before.Reason && m.Diagnostic != nil {
			m.Diagnostic(reason)
		}
		return due, err
	}
	resetFailure := func(reason string) {
		s.Recovery.Failures = 0
		s.Recovery.FailureSince = time.Time{}
		s.Recovery.HealthySince = time.Time{}
		s.Recovery.Reason = reason
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	engine, err := m.Engine()
	if err != nil {
		return blocked("Contrôle Docker impossible : " + err.Error())
	}
	defer engine.Close()
	if _, err = engine.Negotiate(ctx); err != nil {
		return blocked("Docker inaccessible ; aucune réparation automatique du moteur")
	}
	c, err := engine.Container(ctx, ContainerName)
	if errors.Is(err, docker.ErrNotFound) {
		return blocked("Conteneur absent ; restauration explicite nécessaire, données conservées")
	}
	if err != nil {
		return blocked("Contrôle du conteneur impossible")
	}
	if err = m.validateContainer(c, s); err != nil {
		return false, err
	}
	if err = m.syncPolicy(ctx, engine, c, s); err != nil {
		return false, err
	}
	if s.PendingStop && !s.Recovery.Suspended {
		return true, nil
	}
	if s.Recovery.Suspended {
		return false, nil
	}
	if s.Mode != "auto" || s.Desired != "running" {
		resetFailure("Récupération automatique suspendue par le mode ou l'arrêt volontaire")
		return save(false)
	}
	now := m.Now()
	if c.State.Paused {
		return blocked("Conteneur en pause ; intervention explicite nécessaire")
	}
	if c.State.Running && !c.State.Restarting && c.State.Health.Status == "healthy" {
		s.Recovery.Failures, s.Recovery.FailureSince, s.Recovery.Reason = 0, time.Time{}, "Jeedom sain"
		if s.Recovery.HealthySince.IsZero() {
			s.Recovery.HealthySince = now
		}
		if now.Sub(s.Recovery.HealthySince) >= StablePeriod {
			s.Recovery.Attempts = 0
			s.Recovery.NextAttempt = time.Time{}
			s.Recovery.GraceUntil = time.Time{}
		}
		return save(false)
	}
	if c.State.Restarting || inGrace(c, s, now) {
		resetFailure("Démarrage ou relance Docker en cours ; période de grâce")
		return save(false)
	}
	if c.State.Running && c.State.Health.Status != "unhealthy" && c.State.Health.Status != "starting" {
		return blocked("Santé Jeedom absente ou inconnue ; vérifiez le HEALTHCHECK de l'image")
	}
	s.Recovery.HealthySince = time.Time{}
	if s.Recovery.Failures == 0 {
		s.Recovery.FailureSince = now
	}
	if s.Recovery.Failures < ConfirmationSamples {
		s.Recovery.Failures++
	}
	s.Recovery.Reason = fmt.Sprintf("Panne observée (%d/%d) : conteneur %s, santé %s, code de sortie %d", s.Recovery.Failures, ConfirmationSamples, c.State.Status, c.State.Health.Status, c.State.ExitCode)
	if s.Recovery.Failures < ConfirmationSamples || now.Sub(s.Recovery.FailureSince) < ConfirmationDelay {
		return save(false)
	}
	if s.Recovery.Attempts >= MaxAttempts {
		s.Recovery.Suspended = true
		s.Recovery.Reason = "Trois tentatives sans stabilité durable ; récupération suspendue. Consultez l'activité puis utilisez Réessayer."
		// Record suspension before touching Docker; a crash cannot reset the budget.
		if err = SaveState(m.StatePath, s); err != nil {
			return false, err
		}
		if m.Diagnostic != nil {
			m.Diagnostic(s.Recovery.Reason)
		}
		return false, m.syncPolicy(ctx, engine, c, s)
	}
	return save(!now.Before(s.Recovery.NextAttempt))
}

func inGrace(c docker.Container, s State, now time.Time) bool {
	// A health grace period protects a running startup, never a container that
	// has already exited (including immediately after an image replacement).
	if !c.State.Running {
		return false
	}
	if now.Before(s.Recovery.GraceUntil) {
		return true
	}
	return !c.State.StartedAt.IsZero() && now.Before(c.State.StartedAt.Add(time.Duration(s.Settings.HealthTimeout)*time.Second))
}

func (m *Manager) recoverWork() tasks.Work {
	return func(ctx context.Context, p *tasks.Progress) (result error) {
		s, err := LoadState(m.StatePath)
		if err != nil {
			return err
		}
		if s.PendingStop {
			return m.ActionWork("stop", "")(ctx, p)
		}
		if s.Mode != "auto" || s.Desired != "running" || s.Recovery.Suspended || s.Recovery.Attempts >= MaxAttempts {
			return errors.New("récupération annulée : intention modifiée")
		}
		ctx, cancel := context.WithTimeout(ctx, time.Duration(s.Settings.HealthTimeout)*time.Second+3*time.Minute)
		defer cancel()
		engine, _, err := m.connectEngine(ctx)
		if err != nil {
			return err
		}
		defer engine.Close()
		c, err := engine.Container(ctx, ContainerName)
		if err != nil {
			return err
		}
		if err = m.validateContainer(c, s); err != nil {
			return err
		}
		if c.State.Restarting || c.State.Paused || inGrace(c, s, m.Now()) || (c.State.Running && c.State.Health.Status != "unhealthy" && c.State.Health.Status != "starting") {
			return p.Step("État déjà rétabli ou relance en cours ; aucune action supplémentaire")
		}
		// Charge the attempt before any mutation, including a failed/unknown response.
		s.Recovery.Attempts++
		s.Recovery.LastAttempt = m.Now()
		s.Recovery.NextAttempt = m.Now().Add(time.Duration(1<<s.Recovery.Attempts) * time.Minute)
		s.Recovery.GraceUntil = m.Now().Add(time.Duration(s.Settings.HealthTimeout) * time.Second)
		s.Recovery.Failures, s.Recovery.FailureSince = 0, time.Time{}
		s.Recovery.LastResult = "Tentative en cours ; résultat à vérifier en cas d'interruption"
		if err = SaveState(m.StatePath, s); err != nil {
			return err
		}
		defer func() {
			if result != nil {
				s.Recovery.LastResult = "Échec de récupération : " + result.Error()
			} else {
				s.Recovery.LastResult = "Jeedom sain après récupération"
				s.Recovery.HealthySince = m.Now()
			}
			result = errors.Join(result, SaveState(m.StatePath, s))
		}()
		if err = p.Step(fmt.Sprintf("Récupération %d/%d : %s", s.Recovery.Attempts, MaxAttempts, s.Recovery.Reason)); err != nil {
			return err
		}
		if err = m.checkStorage(ctx, engine, s); err != nil {
			return err
		}
		if err = m.syncPolicy(ctx, engine, c, s); err != nil {
			return err
		}
		if c.State.Running {
			err = engine.Restart(ctx, c.ID)
		} else {
			if err = m.CheckPort(); err == nil {
				err = engine.Start(ctx, c.ID)
			}
		}
		if err != nil {
			return err
		}
		if err = m.waitHealthy(ctx, engine, s); err != nil {
			return err
		}
		return p.Step("Jeedom sain ; budget réarmé après dix minutes de stabilité")
	}
}

// Keep precondition errors visible even when StartWhen cannot create a task.
// The pointer allows managers in restart fixtures to share synchronized diagnostics.
type supervisionStatus struct {
	mu    sync.Mutex
	error string
}

func (m *Manager) SupervisionError() string {
	if m.supervision == nil {
		return ""
	}
	m.supervision.mu.Lock()
	defer m.supervision.mu.Unlock()
	return m.supervision.error
}

func (m *Manager) recordSupervision(err error) {
	if m.supervision == nil {
		return
	}
	message := ""
	if err != nil {
		message = err.Error()
	}
	m.supervision.mu.Lock()
	changed := message != m.supervision.error
	m.supervision.error = message
	m.supervision.mu.Unlock()
	if changed && message != "" && m.Diagnostic != nil {
		m.Diagnostic(message)
	}
}

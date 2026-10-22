package deploy

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/jeedom/jeego/internal/atomicfile"
	"github.com/jeedom/jeego/internal/tasks"
)

var bootIDPattern = regexp.MustCompile(`^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$`)

// Separate from deployment.json so prior versions can still read the deployment.
// Pending is consumed durably before the start request, once per host boot.
type bootState struct {
	SchemaVersion int    `json:"schema_version"`
	InstanceID    string `json:"instance_id"`
	BootID        string `json:"boot_id"`
	Pending       bool   `json:"pending"`
}

func currentBootID() (string, error) {
	b, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	id := strings.TrimSpace(string(b))
	if err != nil || !bootIDPattern.MatchString(id) {
		return "", errors.New("identifiant de démarrage Linux inaccessible ou invalide")
	}
	return id, nil
}

func (m *Manager) bootPath() string { return filepath.Join(filepath.Dir(m.StatePath), "boot.json") }

func (m *Manager) loadBoot() (bootState, error) {
	var b bootState
	err := atomicfile.ReadJSON(m.bootPath(), &b)
	if err != nil {
		return b, err
	}
	id, e := hex.DecodeString(b.InstanceID)
	if e != nil || len(id) != 16 || b.SchemaVersion != 1 || !bootIDPattern.MatchString(b.BootID) {
		return b, errors.New("état de reprise après reboot invalide ; fichier conservé")
	}
	return b, nil
}

// Installation records a baseline before the first service observation, so an
// immediate host reboot is recognized too. Existing boot requests are preserved.
func (m *Manager) seedBoot(s State) error {
	if m.BootID == nil {
		return nil
	}
	id, err := m.BootID()
	if err != nil || !bootIDPattern.MatchString(id) {
		return nil
	}
	b, err := m.loadBoot()
	if errors.Is(err, os.ErrNotExist) || (err == nil && b.InstanceID != s.ID) {
		return atomicfile.WriteJSON(m.bootPath(), bootState{SchemaVersion: 1, InstanceID: s.ID, BootID: id})
	}
	return err
}

func bootEligible(s State) bool {
	return s.Phase == "ready" && s.ImageChange == nil && s.HostChange == nil && s.Reset == nil && s.Mode == "auto" && s.Desired == "running" && !s.PendingStop && !s.Recovery.Suspended
}

// Called under the common operation lock. An unavailable engine keeps the boot
// request pending without turning normal host startup into a confirmed failure.
func (m *Manager) bootDue(ctx context.Context) (due, pending bool, result error) {
	s, err := LoadState(m.StatePath)
	if errors.Is(err, os.ErrNotExist) {
		return false, false, nil
	}
	if err != nil {
		return false, false, err
	}
	if s.Phase != "ready" || s.ImageChange != nil || s.HostChange != nil || s.Reset != nil {
		return false, false, nil
	}
	if m.BootID == nil {
		return false, false, nil
	}
	id, err := m.BootID()
	// No proof of a host reboot: retain the ordinary bounded recovery behavior.
	if err != nil || !bootIDPattern.MatchString(id) {
		return false, false, nil
	}
	b, err := m.loadBoot()
	if errors.Is(err, os.ErrNotExist) || (err == nil && b.InstanceID != s.ID) {
		// First 0.4.1 observation establishes a baseline, not a free recovery.
		b = bootState{SchemaVersion: 1, InstanceID: s.ID, BootID: id}
		return false, false, atomicfile.WriteJSON(m.bootPath(), b)
	}
	if err != nil {
		return false, false, err
	}
	if b.BootID != id {
		b.BootID, b.Pending = id, bootEligible(s)
		if err = atomicfile.WriteJSON(m.bootPath(), b); err != nil {
			return false, false, err
		}
		// Health must be observed continuously in this boot before rearming.
		s.Recovery.Failures, s.Recovery.FailureSince, s.Recovery.HealthySince = 0, time.Time{}, time.Time{}
		if b.Pending {
			s.Recovery.Reason = "Reboot de l’hôte détecté ; reprise de Jeedom en attente"
		}
		if err = SaveState(m.StatePath, s); err != nil {
			return false, false, err
		}
	}
	if !b.Pending {
		return false, false, nil
	}
	clear := func() (bool, bool, error) {
		b.Pending = false
		return false, false, atomicfile.WriteJSON(m.bootPath(), b)
	}
	if !bootEligible(s) {
		return clear()
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	e, err := m.Engine()
	if err != nil {
		return false, true, nil
	}
	defer e.Close()
	if _, err = e.Negotiate(ctx); err != nil {
		return false, true, nil
	}
	c, err := e.Container(ctx, ContainerName)
	if err != nil {
		return false, true, err
	}
	if err = m.validateContainer(c, s); err != nil {
		return false, true, err
	}
	if c.State.Running || c.State.Restarting || c.State.Paused || (c.State.Status != "exited" && c.State.Status != "created") {
		return clear()
	}
	return true, true, nil
}

func (m *Manager) bootWork() tasks.Work {
	return func(ctx context.Context, p *tasks.Progress) (result error) {
		s, err := LoadState(m.StatePath)
		if err != nil {
			return err
		}
		b, err := m.loadBoot()
		if err != nil {
			return err
		}
		if !b.Pending || b.InstanceID != s.ID || !bootEligible(s) {
			return errors.New("reprise après reboot annulée : intention modifiée")
		}
		// No service crash or restart can issue another free start in this boot.
		b.Pending = false
		if err = atomicfile.WriteJSON(m.bootPath(), b); err != nil {
			return err
		}
		s.Recovery.Failures, s.Recovery.FailureSince, s.Recovery.HealthySince = 0, time.Time{}, time.Time{}
		s.Recovery.GraceUntil = m.Now().Add(time.Duration(s.Settings.HealthTimeout) * time.Second)
		s.Recovery.LastResult = "Démarrage après reboot en cours ; budget de récupération inchangé"
		if err = SaveState(m.StatePath, s); err != nil {
			return err
		}
		defer func() {
			if result != nil {
				s.Recovery.LastResult = "Échec du démarrage après reboot : " + result.Error()
			} else {
				s.Recovery.LastResult = "Jeedom sain après reboot de l'hôte"
				s.Recovery.HealthySince = m.Now()
			}
			result = errors.Join(result, SaveState(m.StatePath, s))
		}()
		ctx, cancel := context.WithTimeout(ctx, time.Duration(s.Settings.HealthTimeout)*time.Second+2*time.Minute)
		defer cancel()
		if err = p.Step(fmt.Sprintf("Démarrage après reboot de l'hôte ; budget de récupération conservé : %d/%d", s.Recovery.Attempts, MaxAttempts)); err != nil {
			return err
		}
		e, err := m.Engine()
		if err != nil {
			return err
		}
		defer e.Close()
		if _, err = e.Negotiate(ctx); err != nil {
			return err
		}
		c, err := e.Container(ctx, ContainerName)
		if err != nil {
			return err
		}
		if err = m.validateContainer(c, s); err != nil {
			return err
		}
		if c.State.Paused {
			return errors.New("conteneur en pause ; aucune reprise automatique")
		}
		if err = m.checkStorage(ctx, e, s); err != nil {
			return err
		}
		if err = m.syncPolicy(ctx, e, c, s); err != nil {
			return err
		}
		if !c.State.Running && !c.State.Restarting {
			if err = m.CheckPort(); err != nil {
				return err
			}
			if err = e.Start(ctx, c.ID); err != nil {
				return err
			}
		}
		if err = m.waitHealthy(ctx, e, s); err != nil {
			return err
		}
		return p.Step("Jeedom sain après reboot ; aucune tentative de récupération consommée")
	}
}

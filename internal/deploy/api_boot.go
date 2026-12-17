package deploy

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/jeedom/jeehost/internal/apikey"
	"github.com/jeedom/jeehost/internal/atomicfile"
	"github.com/jeedom/jeehost/internal/lock"
)

const maxAPIBootAttempts = 3

type apiBootRotation struct {
	SchemaVersion int       `json:"schema_version"`
	InstanceID    string    `json:"instance_id"`
	BootID        string    `json:"boot_id"`
	Attempts      int       `json:"attempts"`
	RetryAt       time.Time `json:"retry_at"`
}

// rotateAPIOnBoot runs before ordinary supervision. Linux generates a new
// boot_id on every host boot, including boxes cloned from an install-full image.
// Only our own interrupted replacement plans can be resumed automatically.
func (m *Manager) rotateAPIOnBoot(ctx context.Context) (pending bool, result error) {
	_, err := m.Tasks.StartWhen(ctx, "api-boot-rotate", func() (bool, error) {
		s, err := LoadState(m.StatePath)
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		if s.Phase != "ready" || s.Reset != nil || s.HostChange != nil || s.PendingStop {
			return false, nil
		}
		c, err := apikey.Load(m.apiKeyPath())
		// Legacy containers have no injected API credential: explicit api enable.
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		bootID, err := m.apiBootID()
		if err != nil {
			return false, err
		}
		resume := s.ImageChange != nil && s.ImageChange.APIBootRotation
		pending = c.BootID != bootID || resume
		if !pending {
			return false, nil
		}
		if c.Instance != s.ID {
			return false, errors.New("clé API rattachée à une autre installation ; fichier conservé")
		}
		if s.ImageChange != nil && !resume {
			return false, nil
		}

		path := filepath.Join(filepath.Dir(m.StatePath), "api-boot.json")
		var attempt apiBootRotation
		err = atomicfile.ReadJSON(path, &attempt)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return false, err
		}
		if err == nil && (attempt.SchemaVersion != 1 || !bootIDPattern.MatchString(attempt.BootID) || len(attempt.InstanceID) != 32 || attempt.Attempts < 1 || attempt.Attempts > maxAPIBootAttempts || attempt.RetryAt.IsZero()) {
			return false, errors.New("état de rotation API au démarrage invalide ; fichier conservé")
		}
		if errors.Is(err, os.ErrNotExist) || attempt.InstanceID != s.ID || attempt.BootID != bootID {
			attempt = apiBootRotation{SchemaVersion: 1, InstanceID: s.ID, BootID: bootID}
		}
		if attempt.Attempts >= maxAPIBootAttempts {
			return false, errors.New("renouvellement de l’accès API suspendu après trois échecs ; consultez les événements puis utilisez Forcer la recréation dans Images et maintenance")
		}
		if m.Now().Before(attempt.RetryAt) {
			return false, nil
		}

		// Docker may still be starting. Do not consume retries or block the watchdog.
		probe, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		engine, _, err := m.connectEngine(probe)
		if err != nil {
			return false, nil
		}
		defer engine.Close()
		if container, err := engine.Container(probe, ContainerName); err == nil && (container.State.Paused || container.State.Restarting) {
			return false, nil
		}
		attempt.Attempts++
		attempt.RetryAt = m.Now().Add(time.Duration(attempt.Attempts) * 30 * time.Second)
		// The retry budget survives Jeehost process restarts in this host boot.
		return true, atomicfile.WriteJSON(path, attempt)
	}, m.replaceImageWork(replacementOptions{force: true, local: true, boot: true}))
	if errors.Is(err, lock.ErrBusy) {
		return true, nil
	}
	return pending, err
}

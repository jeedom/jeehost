package tasks

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/jeedom/jeehost/internal/atomicfile"
)

type PowerRequest struct {
	Action    string    `json:"action"`
	ExpiresAt time.Time `json:"expires_at"`
}

func (m *Manager) powerPath() string {
	return filepath.Join(filepath.Dir(m.LockPath), "host-power-pending.json")
}
func (m *Manager) PendingPower() (*PowerRequest, error) {
	var p PowerRequest
	if err := atomicfile.ReadJSON(m.powerPath(), &p); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	if (p.Action != "reboot" && p.Action != "poweroff") || p.ExpiresAt.IsZero() {
		return nil, errors.New("demande d’arrêt hôte invalide")
	}
	if time.Now().Before(p.ExpiresAt) {
		return &p, nil
	}
	return nil, nil
}

// The lease lives in /run and disappears at boot. It prevents new operations
// during the shutdown timer, but expires if systemd cannot stop the host.
func (m *Manager) PowerWork(action string, command func(context.Context, string) error) Work {
	return func(ctx context.Context, p *Progress) error {
		if err := p.Step("Demande confirmée : " + action + " de l’hôte dans 5 secondes"); err != nil {
			return err
		}
		if err := atomicfile.WriteJSON(m.powerPath(), PowerRequest{Action: action, ExpiresAt: time.Now().Add(2 * time.Minute)}); err != nil {
			return err
		}
		if err := command(ctx, action); err != nil {
			return errors.Join(err, os.Remove(m.powerPath()))
		}
		return p.Step("Demande acceptée par systemd ; interruption de l’hôte programmée")
	}
}

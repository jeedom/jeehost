package deploy

import (
	"context"
	"errors"
	"time"

	"github.com/jeedom/jeehost/internal/tasks"
)

// InstallDockerWork prepares only the engine; Jeedom remains a separate action.
func (m *Manager) InstallDockerWork() tasks.Work {
	return func(ctx context.Context, p *tasks.Progress) error {
		if m.Reason != "" {
			return errors.New(m.Reason)
		}
		ctx, cancel := context.WithTimeout(ctx, 25*time.Minute)
		defer cancel()
		// Le moteur et ses plugins peuvent changer : revérifier Compose ensuite.
		defer invalidateComposeProbe()
		if err := m.EnsureDocker(ctx, p.Step); err != nil {
			return err
		}
		return p.Step("Docker est prêt. Vous pouvez installer Jeedom depuis Accueil.")
	}
}

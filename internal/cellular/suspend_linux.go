package cellular

import (
	"context"
	"errors"
	"time"

	"github.com/jeedom/jeego/internal/lock"
	"github.com/jeedom/jeego/internal/tasks"
)

func (m *Manager) internetCheckEnabled() (bool, error) {
	if m.InternetCheckEnabled == nil {
		return true, nil
	}
	return m.InternetCheckEnabled()
}

// SuspendInternet runs under the common operation lock. The network policy is
// already saved, so the monitor can finish this work after an interruption.
func (m *Manager) SuspendInternet(ctx context.Context) (result error) {
	s, err := m.load()
	if err != nil || s == nil || !s.Enabled {
		return err
	}
	defer func() {
		if result != nil {
			m.note("error", result.Error())
		}
	}()
	device, err := m.activeDevice(ctx, s, false)
	if err != nil {
		return err
	}
	if device != "" {
		if _, err := m.nm(ctx, "connection", "down", "uuid", s.UUID); err != nil {
			return err
		}
	}
	if s.Fallback || s.NeedsApply {
		s.Fallback = false
		s.NeedsApply = true
		if err := m.writeProfile(ctx, s); err != nil {
			return err
		}
		s.NeedsApply = false
		if err := m.save(s); err != nil {
			return err
		}
	}
	m.mu.Lock()
	m.failures, m.healthySince, m.lastAttempt = 0, time.Time{}, time.Time{}
	m.internetFailures, m.internetHealthySince, m.internetCheckedAt = 0, time.Time{}, time.Time{}
	m.mu.Unlock()
	m.note("suspended", "")
	return nil
}

func (m *Manager) tickSuspended(ctx context.Context, s *state) {
	readCtx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	device, err := m.activeDevice(readCtx, s, false)
	if err != nil {
		m.note("error", err.Error())
		return
	}
	if device == "" && !s.Fallback && !s.NeedsApply {
		m.note("suspended", "")
		return
	}
	_, err = m.Tasks.StartWhen(ctx, "cellular-suspend", func() (bool, error) {
		enabled, err := m.internetCheckEnabled()
		return err == nil && !enabled && (m.Blocked == nil || !m.Blocked()), err
	}, func(ctx context.Context, p *tasks.Progress) error {
		if err := m.SuspendInternet(ctx); err != nil {
			return err
		}
		return p.Step("Secours 4G suspendu")
	})
	if err != nil && !errors.Is(err, lock.ErrBusy) {
		m.note("error", err.Error())
	}
}

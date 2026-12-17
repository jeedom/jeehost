package network

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"github.com/jeedom/jeehost/internal/atomicfile"
	"github.com/jeedom/jeehost/internal/tasks"
)

const InternetCheckTask = "network-internet-check"

type InternetCheckSettings struct {
	Enabled *bool `json:"enabled"`
}

func (s InternetCheckSettings) Validate() error {
	if s.Enabled == nil {
		return errors.New("indiquez si le contrôle Internet doit être activé")
	}
	return nil
}

func (m *Manager) internetCheckPath() string {
	return filepath.Join(filepath.Dir(m.Tasks.Dir), "network-internet-check.json")
}

func (m *Manager) InternetCheckEnabled() (bool, error) {
	var settings InternetCheckSettings
	err := atomicfile.ReadJSON(m.internetCheckPath(), &settings)
	if errors.Is(err, os.ErrNotExist) {
		return true, nil
	}
	if err != nil || settings.Enabled == nil {
		return false, errors.New("réglage du contrôle Internet illisible")
	}
	return *settings.Enabled, nil
}

// SetInternetCheck runs under the common operation lock, shared with the
// route and modem tasks.
func (m *Manager) SetInternetCheck(enabled bool) error {
	if m.Blocked != nil && m.Blocked() {
		return errors.New("opération réseau ou mise à jour en cours")
	}
	m.uplinkMu.Lock()
	defer m.uplinkMu.Unlock()
	if current, err := m.InternetCheckEnabled(); err == nil && current == enabled {
		return nil
	}
	if err := atomicfile.WriteJSON(m.internetCheckPath(), InternetCheckSettings{Enabled: &enabled}); err != nil {
		return errors.New("enregistrement du contrôle Internet impossible")
	}
	m.uplinkRevision++
	if m.cancelUplinkCheck != nil {
		m.cancelUplinkCheck()
		m.cancelUplinkCheck = nil
	}
	m.uplinks = nil
	m.priority = PriorityReport{}
	return nil
}

func (m *Manager) InternetCheckWork(enabled bool) tasks.Work {
	return func(_ context.Context, p *tasks.Progress) error {
		if err := m.SetInternetCheck(enabled); err != nil {
			return err
		}
		if enabled {
			return p.Step("Contrôle Internet activé")
		}
		return p.Step("Contrôle Internet désactivé")
	}
}

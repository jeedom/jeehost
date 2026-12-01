package network

import (
	"errors"
	"os"
	"path/filepath"

	"github.com/jeedom/jeego/internal/atomicfile"
)

type internetCheckSettings struct {
	Enabled *bool `json:"enabled"`
}

func (m *Manager) internetCheckPath() string {
	return filepath.Join(filepath.Dir(m.Tasks.Dir), "network-internet-check.json")
}

func (m *Manager) InternetCheckEnabled() (bool, error) {
	var settings internetCheckSettings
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
	if err := atomicfile.WriteJSON(m.internetCheckPath(), internetCheckSettings{Enabled: &enabled}); err != nil {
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

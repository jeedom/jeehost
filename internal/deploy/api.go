package deploy

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"github.com/jeedom/jeehost/internal/apikey"
	"github.com/jeedom/jeehost/internal/config"
)

func (m *Manager) checkAPIKeyFile() error {
	_, err := apikey.Load(m.apiKeyPath())
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

func (m *Manager) apiKeyPath() string {
	return filepath.Join(filepath.Dir(m.StatePath), "api-key.json")
}

func (m *Manager) AuthenticateAPI(key string) bool {
	s, err := LoadState(m.StatePath)
	if err != nil {
		return false
	}
	// A cloned credential is rejected as soon as the host boots, even while
	// Docker is still starting its old container. Reads never generate keys.
	bootID, err := m.apiBootID()
	if err != nil {
		return false
	}
	c, err := apikey.Load(m.apiKeyPath())
	return err == nil && c.Instance == s.ID && c.BootID == bootID && c.Matches(key)
}

func (m *Manager) apiBootID() (string, error) {
	if m.BootID == nil {
		return "", errors.New("identifiant de démarrage Linux indisponible")
	}
	id, err := m.BootID()
	if err != nil || !bootIDPattern.MatchString(id) {
		return "", errors.New("identifiant de démarrage Linux inaccessible ou invalide")
	}
	return id, nil
}

func (m *Manager) createJeedom(ctx context.Context, engine Engine, s State) (string, error) {
	bootID, err := m.apiBootID()
	if err != nil {
		return "", err
	}
	c, err := apikey.Ensure(m.apiKeyPath(), s.ID, s.APIKeyGeneration, bootID)
	if err != nil {
		return "", err
	}
	url := m.APIURL
	if url == "" {
		loaded := config.Load(filepath.Join(filepath.Dir(m.SettingsPath), "config.json"))
		url = loaded.Config.APIURL()
	}
	spec := m.spec(s)
	spec.Env = append(spec.Env, "JEEHOST_API_URL="+url, "JEEHOST_API_KEY="+c.Key)
	return engine.CreateContainer(ctx, s.Resources.Container, spec)
}

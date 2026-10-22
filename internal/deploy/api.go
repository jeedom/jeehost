package deploy

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"github.com/jeedom/jeego/internal/apikey"
	"github.com/jeedom/jeego/internal/config"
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
	// No key is created during startup, observation or authentication.
	c, err := apikey.Load(m.apiKeyPath())
	return err == nil && c.Instance == s.ID && c.Matches(key)
}

func (m *Manager) createJeedom(ctx context.Context, engine Engine, s State) (string, error) {
	c, err := apikey.Ensure(m.apiKeyPath(), s.ID, s.APIKeyGeneration)
	if err != nil {
		return "", err
	}
	url := m.APIURL
	if url == "" {
		loaded := config.Load(filepath.Join(filepath.Dir(m.SettingsPath), "config.json"))
		url = loaded.Config.APIURL()
	}
	spec := m.spec(s)
	spec.Env = append(spec.Env, "JEEGO_API_URL="+url, "JEEGO_API_KEY="+c.Key)
	return engine.CreateContainer(ctx, ContainerName, spec)
}

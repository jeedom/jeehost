package deploy

import (
	"context"
	"errors"
	"strings"

	"github.com/jeedom/jeego/internal/tasks"
)

// ImageReference selects a tag or registry digest within an existing repository.
// A local Docker image ID is not a registry manifest digest.
func ImageReference(image, version string) (string, error) {
	version = strings.TrimSpace(version)
	if version == "" {
		return image, nil
	}
	repository := Repository(image)
	ref := repository + ":" + version
	if strings.HasPrefix(version, "sha256:") {
		ref = repository + "@" + version
	} else if strings.Contains(version, "/") {
		ref = version
	}
	if !referencePattern.MatchString(ref) || strings.Contains(ref, "..") || len(ref) > 512 || Repository(ref) != repository {
		return "", errors.New("version invalide : tag ou digest sha256 de ce dépôt requis")
	}
	return ref, nil
}

func (m *Manager) InstallVersionWork(version string) tasks.Work {
	return func(ctx context.Context, p *tasks.Progress) error {
		settings, err := LoadSettings(m.SettingsPath)
		if err != nil {
			return err
		}
		settings.Image, err = ImageReference(settings.Image, version)
		if err != nil {
			return err
		}
		return m.Work(&settings)(ctx, p)
	}
}

func (m *Manager) ImageVersionWork(version string) tasks.Work {
	return m.replaceImageWork(replacementOptions{version: version})
}

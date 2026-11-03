package deploy

import (
	"context"
	"errors"
	"strings"

	"github.com/jeedom/jeego/internal/docker"
	"github.com/jeedom/jeego/internal/tasks"
)

// History contains the two distinct images used before the current image.
// Keep the registry digest and Docker ID separate, including on containerd.
type PreviousImage struct {
	Reference   string `json:"reference"`
	PinnedImage string `json:"pinned_image"`
	ImageID     string `json:"image_id"`
}

func validateImageHistory(repository string, history []PreviousImage) error {
	if len(history) > 2 {
		return errors.New("historique des images trop long")
	}
	seen := map[string]bool{}
	for _, image := range history {
		ref, digest, ok := strings.Cut(image.PinnedImage, "@")
		if selected, err := ImageReference(repository, image.Reference); err != nil || selected != image.Reference || !ok || ref != Repository(repository) || !digestPattern.MatchString(digest) || !digestPattern.MatchString(image.ImageID) || seen[image.PinnedImage] {
			return errors.New("historique des images invalide")
		}
		seen[image.PinnedImage] = true
	}
	return nil
}

func rememberImage(history []PreviousImage, previous PreviousImage, target string) []PreviousImage {
	result := make([]PreviousImage, 0, 2)
	for _, image := range append([]PreviousImage{previous}, history...) {
		if image.PinnedImage == target || (len(result) > 0 && result[0].PinnedImage == image.PinnedImage) {
			continue
		}
		result = append(result, image)
		if len(result) == 2 {
			break
		}
	}
	return result
}

func findPreviousImage(history []PreviousImage, target string) (PreviousImage, error) {
	for _, image := range history {
		if target != "" && image.PinnedImage == target {
			return image, nil
		}
	}
	return PreviousImage{}, errors.New("image absente de l’historique ; actualisez la page")
}

// A tag may have moved since the image was used. Reuse the local digest, or
// download exactly that digest if an external cleanup removed it.
func (m *Manager) preparePreviousImage(ctx context.Context, e Engine, image PreviousImage, p *tasks.Progress) (docker.Image, error) {
	reference := image.PinnedImage
	if s, err := LoadState(m.StatePath); err == nil && s.LegacyPreloaded != nil && s.LegacyPreloaded.pinned() == reference && s.LegacyPreloaded.ImageID == image.ImageID {
		reference = image.ImageID
	}
	local, err := e.InspectImage(ctx, reference)
	if errors.Is(err, docker.ErrNotFound) {
		if err = p.Step("Téléchargement de l’image précédente : " + image.PinnedImage); err != nil {
			return local, err
		}
		if err = e.Pull(ctx, image.PinnedImage, m.Arch, p.Update); err != nil {
			return local, err
		}
		local, err = e.InspectImage(ctx, image.PinnedImage)
	}
	if err != nil {
		return local, err
	}
	if local.ID != image.ImageID || local.Os != "linux" || local.Architecture != m.Arch {
		return local, errors.New("identité de l’image précédente modifiée ou image incompatible")
	}
	return local, nil
}

func (m *Manager) ImageRevertWork(target string) tasks.Work {
	return func(ctx context.Context, p *tasks.Progress) error {
		if target == "" {
			return errors.New("image précédente requise")
		}
		return m.replaceImageWork(replacementOptions{revert: target})(ctx, p)
	}
}

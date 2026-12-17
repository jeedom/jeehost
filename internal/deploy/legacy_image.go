package deploy

import (
	"context"
	"errors"
	"strings"

	"github.com/jeedom/jeehost/internal/docker"
)

// legacyPreloadedImage only decodes deployment states written by older Jeehost.
// No declaration file is read and new installations never populate this field.
type legacyPreloadedImage struct {
	SchemaVersion int             `json:"schema_version"`
	Reference     string          `json:"reference"`
	Platform      string          `json:"platform"`
	ImageID       string          `json:"image_id"`
	Manifest      docker.Manifest `json:"manifest"`
}

func (b legacyPreloadedImage) validate() error {
	s := DefaultSettings()
	s.Image = b.Reference
	if b.SchemaVersion != 1 || s.Validate() != nil || (b.Platform != "linux/arm64" && b.Platform != "linux/amd64") || !digestPattern.MatchString(b.Manifest.Digest) || !digestPattern.MatchString(b.Manifest.ConfigDigest) || (b.Manifest.IndexDigest != "" && !digestPattern.MatchString(b.Manifest.IndexDigest)) || !b.Manifest.MatchesImageID(b.ImageID) {
		return errors.New("déclaration d'image préchargée invalide (référence, plateforme ou identités)")
	}
	if b.Manifest.Digest == b.Manifest.ConfigDigest || (b.Manifest.IndexDigest != "" && (b.Manifest.IndexDigest == b.Manifest.Digest || b.Manifest.IndexDigest == b.Manifest.ConfigDigest)) {
		return errors.New("index, manifeste de plateforme et configuration doivent avoir des digests distincts")
	}
	if _, digest, pinned := strings.Cut(b.Reference, "@"); pinned && digest != b.Manifest.Digest && digest != b.Manifest.IndexDigest {
		return errors.New("digest d'origine différent du manifeste préchargé")
	}
	return nil
}

func (b legacyPreloadedImage) pinned() string {
	return Repository(b.Reference) + "@" + b.Manifest.Digest
}

func (s State) localImageReference() string {
	if b := s.LegacyPreloaded; b != nil && b.pinned() == s.PinnedImage && b.ImageID == s.ImageID {
		return b.ImageID
	}
	return s.PinnedImage
}

// A saved manifest remains usable even if the old registry manifest is retired.
func (m *Manager) activeManifest(ctx context.Context, e Engine, pinned, id string) (docker.Manifest, error) {
	s, err := LoadState(m.StatePath)
	if err == nil && s.LegacyPreloaded != nil && s.LegacyPreloaded.pinned() == pinned && s.LegacyPreloaded.ImageID == id && s.LegacyPreloaded.Platform == "linux/"+m.Arch {
		return s.LegacyPreloaded.Manifest, nil
	}
	return e.ResolvePlatform(ctx, pinned, m.Arch)
}

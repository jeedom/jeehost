package deploy

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/jeedom/jeego/internal/atomicfile"
	"github.com/jeedom/jeego/internal/docker"
)

const PreloadedImagePath = "/etc/jeego/preloaded-image.json"

// PreloadedImage is an explicit, root-owned assertion made by the OS builder.
// Registry manifests and Docker's local identity are deliberately independent.
// RepoDigests are neither required nor synthesized after docker load.
type PreloadedImage struct {
	SchemaVersion int             `json:"schema_version"`
	Reference     string          `json:"reference"`
	Platform      string          `json:"platform"`
	ImageID       string          `json:"image_id"`
	Manifest      docker.Manifest `json:"manifest"`
}

func (b PreloadedImage) validate() error {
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

func (b PreloadedImage) pinned() string { return Repository(b.Reference) + "@" + b.Manifest.Digest }

func (m *Manager) loadPreloaded() (*PreloadedImage, error) {
	if m.PreloadedPath == "" {
		return nil, nil
	}
	// All parent directories must be root controlled, with no symlink redirection.
	for path := m.PreloadedPath; ; path = filepath.Dir(path) {
		info, err := os.Lstat(path)
		if errors.Is(err, os.ErrNotExist) && path == m.PreloadedPath {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		stat, ok := info.Sys().(*syscall.Stat_t)
		if !ok || (stat.Uid != m.preloadedUID && (path == m.PreloadedPath || stat.Uid != 0)) || (info.Mode()&0022 != 0 && !(info.IsDir() && info.Mode()&os.ModeSticky != 0)) || info.Mode()&os.ModeSymlink != 0 || (path == m.PreloadedPath && !info.Mode().IsRegular()) {
			return nil, errors.New("métadonnées préchargées : fichier et parents doivent être contrôlés par root, sans lien ni écriture groupe/autres")
		}
		if path == filepath.Dir(path) {
			break
		}
	}
	var b PreloadedImage
	if err := atomicfile.ReadJSON(m.PreloadedPath, &b); err != nil {
		return nil, fmt.Errorf("métadonnées préchargées illisibles : %w", err)
	}
	if err := b.validate(); err != nil {
		return nil, err
	}
	return &b, nil
}

func (s State) localImageReference() string {
	if b := s.Preloaded; b != nil && b.pinned() == s.PinnedImage && b.ImageID == s.ImageID {
		return b.ImageID
	}
	return s.PinnedImage
}

func (m *Manager) verifyPreloaded(ctx context.Context, e Engine, b *PreloadedImage, settings Settings) error {
	if b.Reference != settings.Image || b.Platform != "linux/"+m.Arch {
		return errors.New("image préchargée différente de la configuration demandée ou de la plateforme hôte")
	}
	image, err := e.InspectImage(ctx, b.ImageID)
	if err != nil {
		return fmt.Errorf("image préchargée absente ou inaccessible ; chargez l'archive Docker avant l'installation : %w", err)
	}
	if image.ID != b.ImageID || image.Os != "linux" || image.Architecture != m.Arch || len(image.Config.Healthcheck.Test) == 0 || image.Config.Healthcheck.Test[0] == "NONE" {
		return errors.New("image préchargée différente, plateforme incorrecte ou HEALTHCHECK absent")
	}
	return nil
}

// A saved manifest remains usable even if the old registry manifest is retired.
func (m *Manager) activeManifest(ctx context.Context, e Engine, pinned, id string) (docker.Manifest, error) {
	s, err := LoadState(m.StatePath)
	if err == nil && s.Preloaded != nil && s.Preloaded.pinned() == pinned && s.Preloaded.ImageID == id && s.Preloaded.Platform == "linux/"+m.Arch {
		return s.Preloaded.Manifest, nil
	}
	return e.ResolvePlatform(ctx, pinned, m.Arch)
}

// Compare the persisted assertion, not a mutable tag or Docker alias.
func samePreloaded(a, b *PreloadedImage) bool { return a != nil && b != nil && *a == *b }

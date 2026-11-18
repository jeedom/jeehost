package deploy

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/jeedom/jeego/internal/atomicfile"
	"github.com/jeedom/jeego/internal/docker"
)

type offlineInstallEngine struct{ *fakeEngine }

func (f *offlineInstallEngine) Resolve(context.Context, string) (docker.Distribution, error) {
	f.resolveCalls++
	return docker.Distribution{}, errors.New("registry unavailable")
}

func TestNewInstallationRequiresRegistryEvenWithLocalImage(t *testing.T) {
	m, f := fixture(t)
	f.pulled = true
	m.Engine = func() (Engine, error) { return &offlineInstallEngine{f}, nil }
	if _, err := m.Run(context.Background(), nil); err == nil || !strings.Contains(err.Error(), "registry unavailable") {
		t.Fatal("new installation bypassed registry", err)
	}
	if f.resolveCalls != 1 || f.pulls != 0 || len(f.volumes) != 0 || f.creates != 0 || f.starts != 0 {
		t.Fatal("resources created before registry resolution", f)
	}
	if _, err := os.Stat(m.StatePath); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("failed resolution persisted a deployment", err)
	}
	// Connectivity returns: download, create and start with no extra settings.
	f.pulled = false
	m.Engine = func() (Engine, error) { return f, nil }
	run(t, m)
	s, err := LoadState(m.StatePath)
	if err != nil || s.Phase != "ready" || s.LegacyPreloaded != nil || s.Desired != "running" || s.Mode != "auto" || f.pulls != 1 || f.starts != 1 || !f.container.State.Running {
		t.Fatal(s, err, f)
	}
	if s.Settings.Image != "ghcr.io/jeedom/core:latest" {
		t.Fatal("unexpected default image:", s.Settings.Image)
	}
}

func TestLegacyDeploymentIdentityRemainsUsableAfterUpgrade(t *testing.T) {
	m, f := fixture(t)
	run(t, m)
	s, err := LoadState(m.StatePath)
	if err != nil {
		t.Fatal(err)
	}
	legacy := legacyPreloadedImage{SchemaVersion: 1, Reference: s.Settings.Image, Platform: "linux/amd64", ImageID: s.ImageID,
		Manifest: docker.Manifest{Digest: "sha256:" + strings.Repeat("d", 64), IndexDigest: testDigest, ConfigDigest: s.ImageID}}
	s.PinnedImage = legacy.pinned()
	s.LegacyPreloaded = &legacy
	// Older releases created the container with the exact local configuration ID.
	f.container.Config.Image = s.ImageID
	if err = atomicfile.WriteJSON(m.StatePath, s); err != nil {
		t.Fatal(err)
	}
	run(t, m)
	if f.creates != 1 || f.pulls != 1 {
		t.Fatal("upgrade replaced the existing deployment", f)
	}
	manifest, err := m.activeManifest(context.Background(), f, s.PinnedImage, s.ImageID)
	if err != nil || manifest != legacy.Manifest {
		t.Fatal(manifest, err)
	}
}

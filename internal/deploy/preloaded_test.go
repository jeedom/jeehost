package deploy

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeedom/jeego/internal/atomicfile"
	"github.com/jeedom/jeego/internal/docker"
)

// Loaded archives intentionally expose no RepoDigests or registry aliases.
type archiveEngine struct {
	*fakeEngine
	network       bool
	local         bool
	localArch, id string
}

func (f *archiveEngine) Negotiate(ctx context.Context) (docker.Version, error) {
	v, err := f.fakeEngine.Negotiate(ctx)
	v.Arch = f.arch
	return v, err
}
func (f *archiveEngine) CreateContainer(ctx context.Context, name string, c docker.Create) (string, error) {
	id, err := f.fakeEngine.CreateContainer(ctx, name, c)
	if err == nil && c.Image == f.id {
		f.container.Image = f.id
	}
	return id, err
}
func (f *archiveEngine) Resolve(ctx context.Context, ref string) (docker.Distribution, error) {
	if !f.network {
		f.resolveCalls++
		return docker.Distribution{}, errors.New("registry disabled")
	}
	return f.fakeEngine.Resolve(ctx, ref)
}
func (f *archiveEngine) ResolvePlatform(ctx context.Context, ref, arch string) (docker.Manifest, error) {
	if !f.network {
		f.platformCalls++
		return docker.Manifest{}, errors.New("registry disabled")
	}
	return f.fakeEngine.ResolvePlatform(ctx, ref, arch)
}
func (f *archiveEngine) Pull(ctx context.Context, ref, arch string, p func(string) error) error {
	if !f.network {
		f.pulls++
		return errors.New("registry disabled")
	}
	return f.fakeEngine.Pull(ctx, ref, arch, p)
}
func (f *archiveEngine) InspectImage(ctx context.Context, ref string) (docker.Image, error) {
	if (ref == testImageID || ref == f.id) && f.local {
		var image docker.Image
		image.ID = f.id
		image.Os = "linux"
		image.Architecture = f.localArch
		image.Config.Healthcheck.Test = []string{"CMD", "health"}
		if f.badHealth {
			image.Config.Healthcheck.Test = nil
		}
		return image, nil
	}
	if f.network && strings.HasSuffix(ref, "@"+f.nextDigest) {
		return f.fakeEngine.InspectImage(ctx, ref)
	}
	return docker.Image{}, docker.ErrNotFound
}
func embeddedFixture(t *testing.T) (*Manager, *archiveEngine, PreloadedImage) {
	t.Helper()
	m, f := fixture(t)
	a := &archiveEngine{fakeEngine: f, local: true, localArch: "amd64", id: testImageID}
	m.Engine = func() (Engine, error) { return a, nil }
	m.preloadedUID = uint32(os.Geteuid())
	m.PreloadedPath = filepath.Join(filepath.Dir(m.SettingsPath), "preloaded-image.json")
	b := PreloadedImage{SchemaVersion: 1, Reference: DefaultImage, Platform: "linux/amd64", ImageID: testImageID, Manifest: docker.Manifest{Digest: "sha256:" + strings.Repeat("d", 64), IndexDigest: testDigest, ConfigDigest: testImageID}}
	if err := atomicfile.WriteJSON(m.PreloadedPath, b); err != nil {
		t.Fatal(err)
	}
	return m, a, b
}
func TestPreloadedInstallNeverContactsRegistry(t *testing.T) {
	for _, online := range []bool{false, true} {
		t.Run(map[bool]string{false: "offline", true: "online"}[online], func(t *testing.T) {
			m, f, b := embeddedFixture(t)
			f.network = online
			run(t, m)
			run(t, m)
			s, err := LoadState(m.StatePath)
			if err != nil {
				t.Fatal(err)
			}
			if s.PinnedImage != b.pinned() || s.ImageID != testImageID || f.container.Config.Image != testImageID || f.resolveCalls != 0 || f.platformCalls != 0 || f.pulls != 0 || len(f.volumes) != 2 {
				t.Fatal(s, f)
			}
			for _, mount := range m.spec(s).HostConfig.Mounts {
				if mount.VolumeOptions == nil || !mount.VolumeOptions.NoCopy {
					t.Fatal("volumes must stay empty before first initialization")
				}
			}
			for _, env := range f.container.Config.Env {
				if strings.Contains(strings.ToUpper(env), "PASSWORD") {
					t.Fatal("shared DB password introduced")
				}
			}
			items, _ := m.Tasks.List()
			if !strings.Contains(strings.Join(items[0].Logs, "\n"), "préchargée") {
				t.Fatal("missing local progress")
			}
		})
	}
}
func TestPreloadedRejectsBeforeResources(t *testing.T) {
	for _, scenario := range []string{"reference", "platform", "local-platform", "missing", "identity", "health", "manifest", "unknown fields", "permissions"} {
		t.Run(scenario, func(t *testing.T) {
			m, f, b := embeddedFixture(t)
			switch scenario {
			case "reference":
				b.Reference = "ghcr.io/jeedom/core:latest"
			case "platform":
				b.Platform = "linux/arm64"
			case "local-platform":
				f.localArch = "arm64"
			case "missing":
				f.local = false
			case "identity":
				f.id = testDigest
			case "health":
				f.badHealth = true
			case "manifest":
				b.Manifest.ConfigDigest = testDigest
				b.ImageID = testImageID
			case "permissions":
				os.Chmod(m.PreloadedPath, 0666)
			}
			if scenario != "permissions" {
				if err := atomicfile.WriteJSON(m.PreloadedPath, b); err != nil {
					t.Fatal(err)
				}
			}
			if scenario == "unknown fields" {
				os.WriteFile(m.PreloadedPath, []byte(`{"schema_version":1,"unexpected":true}`), 0600)
			}
			if _, err := m.Run(context.Background(), nil); err == nil {
				t.Fatal("invalid preload accepted")
			}
			if len(f.volumes) != 0 || f.creates != 0 || f.pulls != 0 || f.resolveCalls != 0 {
				t.Fatal("resources or registry touched")
			}
			if _, err := os.Stat(m.StatePath); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("invalid declaration persisted a plan", err)
			}
		})
	}
}
func TestPreloadedInterruptedInstallResumesExactImage(t *testing.T) {
	m, f, b := embeddedFixture(t)
	f.createErr = errors.New("interruption")
	if _, err := m.Run(context.Background(), nil); err == nil {
		t.Fatal("interruption hidden")
	}
	before, err := LoadState(m.StatePath)
	if err != nil {
		t.Fatal(err)
	}
	// OS metadata can be removed once the validated intent is durable.
	if err = os.Remove(m.PreloadedPath); err != nil {
		t.Fatal(err)
	}
	f.createErr = nil
	run(t, m)
	after, _ := LoadState(m.StatePath)
	if after.ID != before.ID || after.PinnedImage != b.pinned() || after.ImageID != before.ImageID || f.pulls != 0 || f.platformCalls != 0 || len(f.volumes) != 2 {
		t.Fatal(after)
	}
}
func TestPreloadedInterruptedPlanRejectsChangedDeclaration(t *testing.T) {
	m, f, b := embeddedFixture(t)
	f.createErr = errors.New("interruption")
	_, _ = m.Run(context.Background(), nil)
	b.Manifest.Digest = testDigest
	atomicfile.WriteJSON(m.PreloadedPath, b)
	f.createErr = nil
	if _, err := m.Run(context.Background(), nil); err == nil {
		t.Fatal("changed declaration accepted")
	}
	if f.creates != 0 || f.pulls != 0 {
		t.Fatal("changed resources")
	}
}
func TestPreloadedUpdatesAndRevertUseNormalWorkflow(t *testing.T) {
	m, f, b := embeddedFixture(t)
	run(t, m)
	f.network = true
	f.nextDigest = "sha256:" + strings.Repeat("c", 64)
	f.nextImageID = "sha256:" + strings.Repeat("e", 64)
	if _, err := m.Tasks.Run(context.Background(), "image-check", m.ImageCheckWork()); err != nil {
		t.Fatal(err)
	}
	if m.ImageStatus().Status != "available" {
		t.Fatal(m.ImageStatus())
	}
	if _, err := m.Tasks.Run(context.Background(), "image-update", m.ImageUpdateWork(false)); err != nil {
		t.Fatal(err)
	}
	s, err := LoadState(m.StatePath)
	if err != nil || len(s.ImageHistory) != 1 || s.ImageHistory[0].PinnedImage != b.pinned() {
		t.Fatal(s, err)
	}
	if _, err = m.Tasks.Run(context.Background(), "image-revert", m.ImageRevertWork(b.pinned())); err != nil {
		t.Fatal(err)
	}
	s, err = LoadState(m.StatePath)
	if err != nil || s.ImageID != b.ImageID || f.container.Config.Image != b.ImageID || f.pulls != 1 {
		t.Fatal(s, err)
	}
}

func TestPreloadedARM64Installation(t *testing.T) {
	m, f, b := embeddedFixture(t)
	m.Arch = "arm64"
	f.arch = "arm64"
	f.localArch = "arm64"
	b.Platform = "linux/arm64"
	if err := atomicfile.WriteJSON(m.PreloadedPath, b); err != nil {
		t.Fatal(err)
	}
	run(t, m)
	if f.pulls != 0 || f.resolveCalls != 0 {
		t.Fatal("ARM64 used registry")
	}
}

func TestPreloadedDockerStoreIdentitiesRemainDistinct(t *testing.T) {
	for _, store := range []string{"config", "manifest", "index"} {
		t.Run(store, func(t *testing.T) {
			m, f, b := embeddedFixture(t)
			if store == "manifest" {
				b.ImageID = b.Manifest.Digest
			}
			if store == "index" {
				b.ImageID = b.Manifest.IndexDigest
			}
			f.id = b.ImageID
			if err := atomicfile.WriteJSON(m.PreloadedPath, b); err != nil {
				t.Fatal(err)
			}
			run(t, m)
			s, err := LoadState(m.StatePath)
			if err != nil || s.ImageID != b.ImageID || s.PinnedImage != b.pinned() || f.container.Config.Image != b.ImageID {
				t.Fatal(s, err)
			}
		})
	}
}

func TestClassicInstallationStillResolvesWhenLocalImagesExist(t *testing.T) {
	m, f := fixture(t)
	f.pulled = true
	run(t, m)
	state, err := LoadState(m.StatePath)
	if err != nil || state.Preloaded != nil || f.resolveCalls != 1 {
		t.Fatal("classic installation adopted a local tag", state, err, f.resolveCalls)
	}
}

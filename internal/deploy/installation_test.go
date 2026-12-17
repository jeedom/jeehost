package deploy

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/jeedom/jeehost/internal/atomicfile"
	"github.com/jeedom/jeehost/internal/docker"
)

type scriptedManifestEngine struct {
	*fakeEngine
	failures []error
}

func (f *scriptedManifestEngine) Resolve(ctx context.Context, ref string) (docker.Distribution, error) {
	manifest, err := f.fakeEngine.Resolve(ctx, ref)
	if f.resolveCalls <= len(f.failures) {
		return docker.Distribution{}, f.failures[f.resolveCalls-1]
	}
	return manifest, err
}

func TestLunaFirstInstallSurvivesDNSAndClockRecovery(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, f := fixture(t)
		m.installUplink = func(context.Context) (bool, error) { return true, nil }
		engine := &scriptedManifestEngine{f, []error{docker.ErrRegistryDNS, docker.ErrRegistryCertificateNotYetValid}}
		m.Engine = func() (Engine, error) { return engine, nil }
		run(t, m)
		history, err := m.Tasks.List()
		if err != nil || len(history) != 1 || history[0].Status != "succeeded" || f.resolveCalls != 3 || f.pulls != 1 || f.starts != 1 {
			t.Fatalf("history=%v, error=%v, resolve/pull/start=%d/%d/%d", history, err, f.resolveCalls, f.pulls, f.starts)
		}
	})
}

func TestInitialManifestRetriesAreBoundedAndCancellable(t *testing.T) {
	dns := docker.ErrRegistryDNS
	for _, tc := range []struct {
		name    string
		fail    error
		online  bool
		luna    bool
		cancel  bool
		calls   int
		elapsed time.Duration
	}{
		{"persistent DNS", dns, true, true, false, 5, 30 * time.Second},
		{"persistent clock error", docker.ErrRegistryCertificateNotYetValid, true, true, false, 5, 30 * time.Second},
		{"offline", dns, false, true, false, 1, 2 * time.Second},
		{"other host", dns, true, false, false, 1, 0},
		{"unrelated registry error", docker.ErrRegistryUnavailable, true, true, false, 1, 0},
		{"cancel during wait", dns, true, true, true, 1, time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var m Manager
				if tc.luna {
					m.installUplink = func(context.Context) (bool, error) { return tc.online, nil }
				}
				engine := &scriptedManifestEngine{&fakeEngine{}, []error{tc.fail, tc.fail, tc.fail, tc.fail, tc.fail}}
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				want := tc.fail
				if tc.cancel {
					time.AfterFunc(time.Second, cancel)
					want = context.Canceled
				}
				start := time.Now()
				_, err := m.resolveInstallManifest(ctx, engine, DefaultImage)
				if !errors.Is(err, want) || engine.resolveCalls != tc.calls || time.Since(start) != tc.elapsed {
					t.Fatalf("error=%v, calls=%d, elapsed=%v", err, engine.resolveCalls, time.Since(start))
				}
			})
		})
	}
}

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

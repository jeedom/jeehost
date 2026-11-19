package deploy

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/jeedom/jeego/internal/docker"
)

func TestImageReference(t *testing.T) {
	for _, version := range []string{"4.6.3", "v4.6.3-rc.1", testDigest, Repository(DefaultImage) + "@" + testDigest, DefaultImage} {
		ref, err := ImageReference(DefaultImage, version)
		if err != nil || Repository(ref) != Repository(DefaultImage) {
			t.Fatal(version, ref, err)
		}
	}
	for _, version := range []string{"sha256:abc", "sha256:" + strings.Repeat("G", 64), "evil.io/core:1", "x@sha256:" + strings.Repeat("a", 64), "../core", "4.6\n3", "--force", strings.Repeat("a", 129)} {
		if _, err := ImageReference(DefaultImage, version); err == nil {
			t.Fatal("accepted", version)
		}
	}
}

type selectionEngine struct {
	*fakeEngine
	references []string
}

func (e *selectionEngine) ResolvePlatform(ctx context.Context, ref, arch string) (docker.Manifest, error) {
	e.references = append(e.references, ref)
	if ref == Repository(DefaultImage)+":4.6.3" {
		ref = DefaultImage
	}
	return e.fakeEngine.ResolvePlatform(ctx, ref, arch)
}
func (e *selectionEngine) Resolve(ctx context.Context, ref string) (docker.Distribution, error) {
	e.references = append(e.references, ref)
	return e.fakeEngine.Resolve(ctx, ref)
}

func TestInitialImageSelection(t *testing.T) {
	m, f := fixture(t)
	e := &selectionEngine{fakeEngine: f}
	m.Engine = func() (Engine, error) { return e, nil }
	if _, err := m.Tasks.Run(context.Background(), "install-full", m.InstallVersionWork(testDigest)); err != nil {
		t.Fatal(err)
	}
	s, err := LoadState(m.StatePath)
	if err != nil || s.Settings.Image != Repository(DefaultImage)+"@"+testDigest || len(e.references) != 1 || e.references[0] != s.Settings.Image {
		t.Fatal(s, e.references, err)
	}
}

func TestSelectedVersionSurvivesInterruptedReplacement(t *testing.T) {
	for _, version := range []string{"4.6.3", "sha256:" + strings.Repeat("e", 64)} {
		t.Run(version, func(t *testing.T) {
			m, f := fixture(t)
			run(t, m)
			newRemote(f)
			e := &selectionEngine{fakeEngine: f}
			m.Engine = func() (Engine, error) { return e, nil }
			f.createErr = errors.New("interrupted")
			if _, err := m.Tasks.Run(context.Background(), "image-update", m.replaceImageWork(replacementOptions{version: version})); err == nil {
				t.Fatal("expected interruption")
			}
			s, err := LoadState(m.StatePath)
			ref, _ := ImageReference(DefaultImage, version)
			if err != nil || s.ImageChange == nil || s.ImageChange.Reference != ref || s.ImageChange.Target != Repository(DefaultImage)+"@"+f.nextDigest {
				t.Fatal(s, err)
			}
			if _, err = m.Tasks.Run(context.Background(), "image-update", m.replaceImageWork(replacementOptions{version: "4.6.9"})); err == nil {
				t.Fatal("pending target changed")
			}
			f.createErr = nil
			f.resolveErr = errors.New("registry offline")
			if err = imageTask(m, false); err != nil {
				t.Fatal("resume must use local pinned target", err)
			}
			s, err = LoadState(m.StatePath)
			settings, se := LoadSettings(m.SettingsPath)
			if err != nil || se != nil || s.ImageChange != nil || s.Settings.Image != ref || settings.Image != ref || s.ImageID != f.nextImageID {
				t.Fatal(s, settings, err, se)
			}
		})
	}
}

func TestSelectingAliasDoesNotRestartUnchangedImage(t *testing.T) {
	m, f := fixture(t)
	run(t, m)
	if _, err := m.Tasks.Run(context.Background(), "image-update", m.replaceImageWork(replacementOptions{version: "4.6.3"})); err != nil {
		t.Fatal(err)
	}
	s, _ := LoadState(m.StatePath)
	if s.Settings.Image != Repository(DefaultImage)+":4.6.3" || f.stops != 0 || f.creates != 1 {
		t.Fatal(s, f.stops, f.creates)
	}
}

func TestMosquittoVersionPersistsAndResumes(t *testing.T) {
	m, e, _ := setupBroker(t)
	if _, err := m.Tasks.Run(context.Background(), "install", m.MosquittoVersionWork("install", "2.0.22")); err != nil {
		t.Fatal(err)
	}
	s, err := m.loadMosquitto()
	if err != nil || s.Reference != Repository(MosquittoImage)+":2.0.22" {
		t.Fatal(s, err)
	}
	e.nextDigest = "sha256:" + strings.Repeat("e", 64)
	e.nextImageID = "sha256:" + strings.Repeat("f", 64)
	e.removeFailure = true
	if _, err = m.Tasks.Run(context.Background(), "update", m.MosquittoVersionWork("update", e.nextDigest)); err == nil {
		t.Fatal("expected interruption")
	}
	s, err = m.loadMosquitto()
	if err != nil || s.Replacement == nil || s.Replacement.Reference != Repository(MosquittoImage)+"@"+e.nextDigest {
		t.Fatal(s, err)
	}
	if _, err = m.Tasks.Run(context.Background(), "update", m.MosquittoVersionWork("update", "2.0.99")); err == nil {
		t.Fatal("pending version changed")
	}
	e.removeFailure = false
	e.resolveErr = errors.New("offline")
	if _, err = m.Tasks.Run(context.Background(), "update", m.MosquittoWork("update")); err != nil {
		t.Fatal(err)
	}
	s, err = m.loadMosquitto()
	if err != nil || s.Replacement != nil || s.Reference != Repository(MosquittoImage)+"@"+e.nextDigest || !e.broker.State.Running {
		t.Fatal(s, err)
	}
}

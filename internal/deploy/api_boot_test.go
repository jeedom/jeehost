package deploy

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jeedom/jeehost/internal/docker"
	"github.com/jeedom/jeehost/internal/tasks"
)

// Copy the complete installed state, including the deployment identity, key,
// boot marker and history, plus Docker's container environment and volumes.
func cloneInstalledImage(t *testing.T, source *Manager, engine *fakeEngine, n int) (*Manager, *fakeEngine) {
	t.Helper()
	m, f := fixture(t)
	src, dst := filepath.Dir(source.StatePath), filepath.Dir(m.StatePath)
	if err := filepath.WalkDir(src, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if entry.IsDir() {
			return os.MkdirAll(target, 0700)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, 0600)
	}); err != nil {
		t.Fatal(err)
	}
	*f = *engine
	encoded, err := json.Marshal(engine.container)
	if err != nil {
		t.Fatal(err)
	}
	f.container = new(docker.Container)
	if err = json.Unmarshal(encoded, f.container); err != nil {
		t.Fatal(err)
	}
	encoded, err = json.Marshal(engine.volumes)
	if err != nil {
		t.Fatal(err)
	}
	f.volumes = nil
	if err = json.Unmarshal(encoded, &f.volumes); err != nil {
		t.Fatal(err)
	}
	nextBoot(m, n)
	return m, f
}

func TestFullInstalledDiskClonesGetDifferentKeysAutomatically(t *testing.T) {
	source, original := fixture(t)
	run(t, source) // install full during fabrication of the master disk image.
	template := stateOf(t, source)
	template.Recovery.Attempts = 2
	if err := SaveState(source.StatePath, template); err != nil {
		t.Fatal(err)
	}
	sharedKey := containerAPIKey(t, original)
	keys := map[string]bool{sharedKey: true}
	for n := 1; n <= 2; n++ {
		m, f := cloneInstalledImage(t, source, original, n)
		if containerAPIKey(t, f) != sharedKey || m.AuthenticateAPI(sharedKey) {
			t.Fatal("cloned key was accepted before personalization")
		}
		tick(t, m)
		key := containerAPIKey(t, f)
		if keys[key] || !m.AuthenticateAPI(key) || m.AuthenticateAPI(sharedKey) {
			t.Fatal("clones retained a common accepted credential")
		}
		keys[key] = true
		state := stateOf(t, m)
		if state.ID != template.ID || state.PinnedImage != template.PinnedImage || state.ImageID != template.ImageID || state.Recovery.Attempts != 2 || f.pulls != original.pulls || f.resolveCalls != original.resolveCalls || f.platformCalls != original.platformCalls || f.creates != 2 || len(f.volumes) != 2 || len(f.volumeRemoves) != 0 || state.ImageChange != nil {
			t.Fatal("personalization changed image, volumes or recovery budget")
		}
		// Restarting only Jeehost in the same host boot must not rotate again.
		restarted := *m
		restarted.Tasks = tasks.New(filepath.Dir(m.Tasks.Dir), filepath.Dir(m.Tasks.LockPath))
		tick(t, &restarted)
		if containerAPIKey(t, f) != key || f.creates != 2 || !restarted.AuthenticateAPI(key) {
			t.Fatal("Jeehost process restart rotated the credential")
		}
		nextBoot(m, n+2)
		if m.AuthenticateAPI(key) {
			t.Fatal("old boot key accepted")
		}
		tick(t, m)
		if containerAPIKey(t, f) == key || f.creates != 3 || !m.AuthenticateAPI(containerAPIKey(t, f)) {
			t.Fatal("next host boot did not renew the key")
		}
	}
}

func TestBootRotationPreservesStoppedModesAndSuspension(t *testing.T) {
	for _, scenario := range []string{"manual", "maintenance", "stopped", "suspended"} {
		t.Run(scenario, func(t *testing.T) {
			m, f, _ := supervised(t)
			state := stateOf(t, m)
			if scenario == "manual" || scenario == "maintenance" {
				state.Mode = scenario
			}
			if scenario == "stopped" {
				state.Desired = "stopped"
			}
			state.Recovery.Attempts = 2
			if scenario == "suspended" {
				state.Recovery.Suspended = true
				state.Recovery.Attempts = MaxAttempts
			}
			if err := SaveState(m.StatePath, state); err != nil {
				t.Fatal(err)
			}
			old := containerAPIKey(t, f)
			stoppedAfterBoot(f)
			nextBoot(m, 1)
			tick(t, m)
			after := stateOf(t, m)
			if containerAPIKey(t, f) == old || !m.AuthenticateAPI(containerAPIKey(t, f)) || after.Mode != state.Mode || after.Desired != state.Desired || after.Recovery != state.Recovery || f.starts != 1 || f.container.State.Running {
				t.Fatal("boot personalization overrode a stopped/suspended installation")
			}
		})
	}
}

func TestBootRotationWaitsForDockerAndResumesItsOwnInterruptedPlan(t *testing.T) {
	m, f, now := supervised(t)
	old := containerAPIKey(t, f)
	nextBoot(m, 1)
	f.negotiateErr = errors.New("Docker still starting")
	tick(t, m)
	items, _ := m.Tasks.List()
	if len(items) != 1 || f.creates != 1 || m.AuthenticateAPI(old) {
		t.Fatal("unavailable Docker consumed a rotation attempt or accepted a cloned key")
	}
	f.negotiateErr = nil
	f.createErr = errors.New("create failed")
	tick(t, m)
	state := stateOf(t, m)
	if state.ImageChange == nil || !state.ImageChange.APIBootRotation {
		t.Fatal("boot plan was not retained")
	}
	pendingKey, err := os.ReadFile(m.apiKeyPath())
	if err != nil {
		t.Fatal(err)
	}
	f.createErr = nil
	*now = now.Add(31 * time.Second)
	restarted := *m
	restarted.Tasks = tasks.New(filepath.Dir(m.Tasks.Dir), filepath.Dir(m.Tasks.LockPath))
	if err = restarted.Tasks.Recover(); err != nil {
		t.Fatal(err)
	}
	tick(t, &restarted)
	resumedKey, _ := os.ReadFile(m.apiKeyPath())
	if string(pendingKey) != string(resumedKey) || !restarted.AuthenticateAPI(containerAPIKey(t, f)) || stateOf(t, m).ImageChange != nil || f.pulls != 1 {
		t.Fatal("resumed boot rotation generated another key or image")
	}
}

func TestBootRotationHasBoundedRetriesAcrossServiceRestarts(t *testing.T) {
	m, f, now := supervised(t)
	nextBoot(m, 1)
	f.stopErr = errors.New("stop refused")
	for n := 0; n < 6; n++ {
		restarted := *m
		err := restarted.Tick(context.Background())
		m.Tasks.Wait()
		if n < maxAPIBootAttempts && err != nil {
			t.Fatal(err)
		}
		if n >= maxAPIBootAttempts && (err == nil || !strings.Contains(err.Error(), "trois échecs") || m.SupervisionError() == "") {
			t.Fatal("exhausted rotation must explain its block", err)
		}
		*now = now.Add(2 * time.Minute)
	}
	if f.stops != maxAPIBootAttempts || f.creates != 1 {
		t.Fatal("rotation retried without a bound", f.stops)
	}
}

func TestBootRotationNeverResumesAnUnrelatedImageUpdate(t *testing.T) {
	m, f := fixture(t)
	run(t, m)
	state := stateOf(t, m)
	state.Mode = "maintenance"
	state.ImageChange = &ImageChange{Target: state.PinnedImage, ImageID: state.ImageID, Phase: "prepared", Mode: "auto", WasRunning: true}
	if err := SaveState(m.StatePath, state); err != nil {
		t.Fatal(err)
	}
	nextBoot(m, 1)
	tick(t, m)
	if f.stops != 0 || f.creates != 1 || stateOf(t, m).ImageChange == nil {
		t.Fatal("boot rotation adopted unrelated maintenance")
	}
}

func TestBootIdentityUnavailableFailsClosedWithoutContainerMutation(t *testing.T) {
	m, f := fixture(t)
	run(t, m)
	key := containerAPIKey(t, f)
	m.BootID = func() (string, error) { return "", errors.New("boot identity inaccessible") }
	if m.AuthenticateAPI(key) {
		t.Fatal("API authenticated without boot identity")
	}
	if err := m.Tick(context.Background()); err == nil || f.stops != 0 || f.creates != 1 {
		t.Fatal("missing boot identity silently changed the container")
	}
}

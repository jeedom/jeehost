package deploy

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/jeedom/jeehost/internal/apikey"
)

func containerAPIKey(t *testing.T, f *fakeEngine) string {
	t.Helper()
	for _, env := range f.container.Config.Env {
		if value, ok := strings.CutPrefix(env, "JEEHOST_API_KEY="); ok {
			return value
		}
	}
	t.Fatal("API key not injected")
	return ""
}

func TestAPIKeyInjectedAtRuntimeAndPreservedAcrossRestarts(t *testing.T) {
	m, f := fixture(t)
	if m.AuthenticateAPI("anything") {
		t.Fatal("uninstalled deployment authenticated")
	}
	if _, err := os.Stat(m.apiKeyPath()); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("read generated a credential")
	}
	m.APIURL = "http://127.0.0.1:8282/api/v1"
	run(t, m)
	key := containerAPIKey(t, f)
	if !m.AuthenticateAPI(key) || m.AuthenticateAPI("") {
		t.Fatal("API credential rejected")
	}
	foundURL := false
	for _, env := range f.container.Config.Env {
		if env == "JEEHOST_API_URL="+m.APIURL {
			foundURL = true
		}
	}
	if !foundURL {
		t.Fatal("API endpoint not injected")
	}
	if _, err := m.Action(context.Background(), "restart", ""); err != nil {
		t.Fatal(err)
	}
	run(t, m)
	if containerAPIKey(t, f) != key || !m.AuthenticateAPI(key) {
		t.Fatal("restart changed credential")
	}
	report, _ := json.Marshal(m.Observe(context.Background()))
	items, _ := m.Tasks.List()
	history, _ := json.Marshal(items)
	if strings.Contains(string(report)+string(history), key) {
		t.Fatal("API key leaked to public state/history")
	}
	before := f.platformCalls
	if _, err := m.Tasks.Run(context.Background(), "api-enable", m.RecreateAPIWork(false)); err != nil {
		t.Fatal(err)
	}
	if f.platformCalls != before || f.pulls != 1 || containerAPIKey(t, f) != key {
		t.Fatal("API enable changed image or credential")
	}
}

func TestAPIRotationResumesWithSameKeyAfterCreationFailure(t *testing.T) {
	m, f := fixture(t)
	run(t, m)
	old := containerAPIKey(t, f)
	initial, _ := LoadState(m.StatePath)
	initialPlatforms := f.platformCalls
	f.createErr = errors.New("creation failed")
	if _, err := m.Tasks.Run(context.Background(), "api-rotate", m.RecreateAPIWork(true)); err == nil {
		t.Fatal("failure hidden")
	}
	pending, _ := LoadState(m.StatePath)
	credential, err := apikey.Load(m.apiKeyPath())
	if err != nil || pending.ImageChange == nil || credential.Key == old || m.AuthenticateAPI(old) {
		t.Fatal("rotation not persisted", err)
	}
	f.createErr = nil
	// Even an image-update retry must retain the pinned target and generation.
	if err = imageTask(m, false); err != nil {
		t.Fatal(err)
	}
	after, _ := LoadState(m.StatePath)
	if containerAPIKey(t, f) != credential.Key || !m.AuthenticateAPI(credential.Key) || after.APIKeyGeneration == "" || after.ImageChange != nil || after.PinnedImage != initial.PinnedImage || after.ImageID != initial.ImageID || f.pulls != 1 || f.platformCalls != initialPlatforms {
		t.Fatal("resumed rotation changed target or key")
	}
}

func TestAPIRotationKeepsOldKeyUntilOldContainerRemoved(t *testing.T) {
	m, f := fixture(t)
	run(t, m)
	old := containerAPIKey(t, f)
	f.stopErr = errors.New("stop refused")
	if _, err := m.Tasks.Run(context.Background(), "api-rotate", m.RecreateAPIWork(true)); err == nil {
		t.Fatal("stop failure hidden")
	}
	if !m.AuthenticateAPI(old) || containerAPIKey(t, f) != old || f.removes != 0 {
		t.Fatal("credential changed while old container remained")
	}
	f.stopErr = nil
	if _, err := m.Tasks.Run(context.Background(), "api-rotate", m.RecreateAPIWork(true)); err != nil {
		t.Fatal(err)
	}
	if m.AuthenticateAPI(old) || !m.AuthenticateAPI(containerAPIKey(t, f)) {
		t.Fatal("old key survived rotation")
	}
}

func TestAPIEnableMigratesLegacyContainerAndRejectsCorruptKeyBeforeStopping(t *testing.T) {
	for _, scenario := range []string{"legacy", "corrupt"} {
		t.Run(scenario, func(t *testing.T) {
			m, f := fixture(t)
			run(t, m)
			if scenario == "legacy" {
				f.container.Config.Env = []string{"TZ=" + DefaultSettings().Timezone}
				os.Remove(m.apiKeyPath())
			} else {
				os.WriteFile(m.apiKeyPath(), []byte("broken"), 0600)
			}
			_, err := m.Tasks.Run(context.Background(), "api-enable", m.RecreateAPIWork(false))
			if scenario == "corrupt" {
				if err == nil || f.stops != 0 || f.removes != 0 || !f.container.State.Running {
					t.Fatal("corrupt credential interrupted Jeedom")
				}
			} else if err != nil || !m.AuthenticateAPI(containerAPIKey(t, f)) || f.creates != 2 || f.pulls != 1 {
				t.Fatal("legacy migration failed", err)
			}
		})
	}
}

func TestInterruptedInitialCreationKeepsItsCredential(t *testing.T) {
	m, f := fixture(t)
	f.createAfter = func() { f.inspectErr = errors.New("connection lost after create") }
	if _, err := m.Run(context.Background(), nil); err == nil {
		t.Fatal("connection failure hidden")
	}
	key := containerAPIKey(t, f)
	f.inspectErr = nil
	f.createAfter = nil
	run(t, m)
	if containerAPIKey(t, f) != key || !m.AuthenticateAPI(key) || f.creates != 1 {
		t.Fatal("retry recreated credential or container")
	}
}

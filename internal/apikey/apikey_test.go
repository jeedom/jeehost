package apikey

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCredentialLifetimeAndIsolation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "api-key.json")
	instance := strings.Repeat("a", 32)
	first, err := Ensure(path, instance, "", "boot-1")
	if err != nil || !first.Matches(first.Key) || first.Matches("") || first.Matches(strings.Repeat("b", 64)) {
		t.Fatal("credential generation/authentication failed", err)
	}
	again, err := Ensure(path, instance, "", "boot-1")
	if err != nil || again != first {
		t.Fatal("credential unexpectedly changed", err)
	}
	rotated, err := Ensure(path, instance, strings.Repeat("c", 32), "boot-1")
	if err != nil || rotated.Key == first.Key || rotated.Matches(first.Key) {
		t.Fatal("rotation failed", err)
	}
	resumed, err := Ensure(path, instance, rotated.Generation, "boot-1")
	if err != nil || resumed != rotated {
		t.Fatal("interrupted rotation changed its credential", err)
	}
	reset, err := Ensure(path, strings.Repeat("d", 32), rotated.Generation, "boot-1")
	if err != nil || reset.Key == rotated.Key {
		t.Fatal("new installation reused credential", err)
	}
	other, err := Ensure(filepath.Join(t.TempDir(), "api-key.json"), instance, "", "boot-1")
	if err != nil || other.Key == first.Key {
		t.Fatal("independent deployments shared a credential", err)
	}
	info, _ := os.Stat(path)
	if info.Mode().Perm() != 0600 {
		t.Fatal("credential file is not private")
	}
}

func TestInvalidOrExposedCredentialIsPreserved(t *testing.T) {
	for _, scenario := range []string{"corrupt", "public", "symlink"} {
		t.Run(scenario, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "api-key.json")
			instance := strings.Repeat("a", 32)
			if _, err := Ensure(path, instance, "", "boot-1"); err != nil {
				t.Fatal(err)
			}
			if scenario == "corrupt" {
				os.WriteFile(path, []byte(`{"key":"SECRET"}`), 0600)
			}
			if scenario == "public" {
				os.Chmod(path, 0644)
			}
			if scenario == "symlink" {
				os.Rename(path, path+".original")
				os.Symlink(path+".original", path)
			}
			before, _ := os.ReadFile(path)
			if _, err := Ensure(path, instance, strings.Repeat("b", 32), "boot-1"); err == nil || strings.Contains(err.Error(), "SECRET") {
				t.Fatal("unsafe credential accepted or leaked")
			}
			after, _ := os.ReadFile(path)
			if string(before) != string(after) {
				t.Fatal("unsafe credential was overwritten")
			}
		})
	}
}

func TestNewHostBootRenewsCredentialOnce(t *testing.T) {
	path := filepath.Join(t.TempDir(), "api-key.json")
	instance := strings.Repeat("a", 32)
	old, err := Ensure(path, instance, "", "boot-1")
	if err != nil {
		t.Fatal(err)
	}
	renewed, err := Ensure(path, instance, "", "boot-2")
	if err != nil || renewed.Key == old.Key || renewed.BootID != "boot-2" {
		t.Fatal("cloned boot credential was reused", err)
	}
	resumed, err := Ensure(path, instance, "", "boot-2")
	if err != nil || resumed != renewed {
		t.Fatal("same boot generated a second credential", err)
	}
}

package luna

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func automaticButton(t *testing.T) (*Button, []byte) {
	t.Helper()
	dir := t.TempDir()
	b := DefaultButton()
	b.HandlerPath, b.ProfilePath = filepath.Join(dir, "button"), filepath.Join(dir, "hardware")
	b.ModelPath, b.CompatiblePath = filepath.Join(dir, "model"), filepath.Join(dir, "compatible")
	original, err := os.ReadFile("testdata/battery_power_switch")
	if err != nil {
		t.Fatal(err)
	}
	for path, data := range map[string][]byte{
		b.HandlerPath:    original,
		b.ModelPath:      []byte("Rockchip RK3328 EVB\x00"),
		b.CompatiblePath: []byte("rockchip,rk3328-evb\x00rockchip,rk3328\x00"),
	} {
		if err := os.WriteFile(path, data, 0644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chmod(b.HandlerPath, 0755); err != nil {
		t.Fatal(err)
	}
	return b, original
}

func TestAutomaticIdentityUsesObservedTreeAndManufacturerHandler(t *testing.T) {
	b, original := automaticButton(t)
	if _, _, ok := b.identified(); !ok || b.Available() {
		t.Fatal("observed Luna must be identified but not available before integration")
	}
	for range 2 {
		if err := b.Ensure(); err != nil || !b.Available() {
			t.Fatal("automatic Luna integration failed", err)
		}
	}
	data, err := os.ReadFile(b.HandlerPath)
	if err != nil || !bytes.Equal(data, append([]byte("#!/bin/sh\n"+b.hook()), original[len("#!/bin/sh\n"):]...)) {
		t.Fatal("manufacturer body changed or hook duplicated", err)
	}
	// Parse syntax only: never execute the real manufacturer's reset/battery code.
	if err := exec.Command("/bin/sh", "-n", b.HandlerPath).Run(); err != nil {
		t.Fatal(err)
	}
	// Plugin recopy and reconciliation must work without creating a root profile.
	if err := os.WriteFile(b.HandlerPath, original, 0755); err != nil {
		t.Fatal(err)
	}
	if b.Available() {
		t.Fatal("missing hook advertised")
	}
	if err := b.Ensure(); err != nil || !b.Available() {
		t.Fatal("manufacturer recopy not reconciled", err)
	}
	if _, err := os.Stat(b.ProfilePath); !os.IsNotExist(err) {
		t.Fatal("automatic detection created an explicit profile", err)
	}
}

func TestAutomaticIdentityFailsClosed(t *testing.T) {
	for _, scenario := range []string{"no-button", "generic-script", "modified-script", "non-executable", "unsafe-button", "generic-model", "generic-compatible", "missing-model", "missing-compatible", "model-symlink", "compatible-symlink", "explicit-other", "unsafe-profile", "profile-symlink", "unknown-hook"} {
		t.Run(scenario, func(t *testing.T) {
			b, original := automaticButton(t)
			write := func(path, value string) {
				t.Helper()
				if err := os.WriteFile(path, []byte(value), 0644); err != nil {
					t.Fatal(err)
				}
			}
			remove := func(path string) {
				t.Helper()
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
			}
			switch scenario {
			case "no-button":
				remove(b.HandlerPath)
			case "generic-script":
				write(b.HandlerPath, "#!/bin/sh\nexit 0\n")
			case "modified-script":
				write(b.HandlerPath, string(original)+"# changed\n")
			case "non-executable", "unsafe-button":
				mode := os.FileMode(0644)
				if scenario == "unsafe-button" {
					mode = 0777
				}
				if err := os.Chmod(b.HandlerPath, mode); err != nil {
					t.Fatal(err)
				}
			case "generic-model":
				write(b.ModelPath, "Rockchip RK3328\x00")
			case "generic-compatible":
				write(b.CompatiblePath, "rockchip,rk3328\x00")
			case "missing-model":
				remove(b.ModelPath)
			case "missing-compatible":
				remove(b.CompatiblePath)
			case "model-symlink", "compatible-symlink", "profile-symlink":
				path := b.ModelPath
				if scenario == "compatible-symlink" {
					path = b.CompatiblePath
				}
				if scenario == "profile-symlink" {
					path = b.ProfilePath
					write(path, "luna\n")
				}
				if err := os.Rename(path, path+"-target"); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(path+"-target", path); err != nil {
					t.Fatal(err)
				}
			case "explicit-other":
				write(b.ProfilePath, "other\n")
			case "unsafe-profile":
				write(b.ProfilePath, "luna\n")
				if err := os.Chmod(b.ProfilePath, 0666); err != nil {
					t.Fatal(err)
				}
			case "unknown-hook":
				write(b.HandlerPath, "#!/bin/sh\n"+hookStart+"unknown\n"+hookEnd+string(original[len("#!/bin/sh\n"):]))
			}
			before, _ := os.ReadFile(b.HandlerPath)
			if _, _, ok := b.identified(); ok || b.Available() {
				t.Fatal("unqualified Luna recovery enabled")
			}
			if err := b.Ensure(); err != nil {
				t.Fatal(err)
			}
			after, _ := os.ReadFile(b.HandlerPath)
			if !bytes.Equal(before, after) {
				t.Fatal("unqualified handler modified")
			}
		})
	}
}

func TestButtonRequiresPositiveIdentityAndExistingHandler(t *testing.T) {
	dir := t.TempDir()
	b := &Button{HandlerPath: filepath.Join(dir, "button"), ProfilePath: filepath.Join(dir, "hardware"), Executable: "/usr/local/bin/jeehost"}
	if b.Available() {
		t.Fatal("absent button detected")
	}
	if err := os.WriteFile(b.ProfilePath, []byte("luna\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, ok := b.identified(); ok {
		t.Fatal("Luna without a button")
	}
	original := "#!/bin/sh\n# manufacturer\necho untouched\n"
	if err := os.WriteFile(b.HandlerPath, []byte(original), 0755); err != nil {
		t.Fatal(err)
	}
	if err := b.Ensure(); err != nil {
		t.Fatal(err)
	}
	if !b.Available() {
		t.Fatal("identified button not integrated")
	}
	first, _ := os.ReadFile(b.HandlerPath)
	if !strings.HasSuffix(string(first), strings.TrimPrefix(original, "#!/bin/sh\n")) {
		t.Fatal("manufacturer behavior changed")
	}
	if err := b.Ensure(); err != nil {
		t.Fatal(err)
	}
	second, _ := os.ReadFile(b.HandlerPath)
	if string(first) != string(second) {
		t.Fatal("hook duplicated")
	}
	// A plugin update may replace the script: availability must fail closed and
	// reconciliation must restore exactly one hook.
	os.WriteFile(b.HandlerPath, []byte(original), 0755)
	if b.Available() {
		t.Fatal("overwritten integration still advertised")
	}
	if err := b.Ensure(); err != nil || !b.Available() {
		t.Fatal("plugin overwrite not repaired", err)
	}
	os.Remove(b.ProfilePath)
	if b.Available() {
		t.Fatal("handler alone identifies a Luna")
	}
	os.WriteFile(b.ProfilePath, []byte("other\n"), 0600)
	if _, _, ok := b.identified(); ok {
		t.Fatal("other model detected as Luna")
	}
	os.WriteFile(b.ProfilePath, []byte("luna\n"), 0666)
	os.Chmod(b.ProfilePath, 0666)
	if _, _, ok := b.identified(); ok {
		t.Fatal("untrusted profile accepted")
	}
}

func TestHookConsumesOnlyHandledEventsAndPreservesFallback(t *testing.T) {
	for _, handled := range []bool{false, true} {
		dir := t.TempDir()
		witness := filepath.Join(dir, "normal-action")
		b := &Button{HandlerPath: filepath.Join(dir, "button"), ProfilePath: filepath.Join(dir, "hardware"), Executable: "/bin/false"}
		if handled {
			b.Executable = "/bin/true"
		}
		os.WriteFile(b.ProfilePath, []byte("luna"), 0600)
		os.WriteFile(b.HandlerPath, []byte("#!/bin/sh\nprintf normal > '"+witness+"'\n"), 0700)
		if err := b.Ensure(); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command("/bin/sh", b.HandlerPath)
		cmd.Env = []string{"ACTION=released", "SEEN=0"}
		if err := cmd.Run(); err != nil {
			t.Fatal(err)
		}
		_, err := os.Stat(witness)
		if handled && !os.IsNotExist(err) {
			t.Fatal("captured button reached manufacturer action")
		}
		if !handled && err != nil {
			t.Fatal("unhandled button lost manufacturer behavior", err)
		}
	}
}
func TestButtonRefusesSymlinksAndUnknownHooks(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target")
	os.WriteFile(target, []byte("#!/bin/sh\n"), 0700)
	profile := filepath.Join(dir, "hardware")
	os.WriteFile(profile, []byte("luna"), 0600)
	b := &Button{HandlerPath: filepath.Join(dir, "button"), ProfilePath: profile, Executable: "/usr/local/bin/jeehost"}
	os.Symlink(target, b.HandlerPath)
	if _, _, ok := b.identified(); ok {
		t.Fatal("symlink handler accepted")
	}
	os.Remove(b.HandlerPath)
	os.WriteFile(b.HandlerPath, []byte("#!/bin/sh\n"+hookStart+"unknown\n"+hookEnd), 0700)
	if err := b.Ensure(); err == nil {
		t.Fatal("unknown existing hook overwritten")
	}
}

func TestButtonRejectsNonExecutableAndNonRegularHandlers(t *testing.T) {
	dir := t.TempDir()
	b := &Button{HandlerPath: filepath.Join(dir, "button"), ProfilePath: filepath.Join(dir, "hardware"), Executable: "/usr/local/bin/jeehost"}
	if err := os.WriteFile(b.ProfilePath, []byte("luna\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(b.HandlerPath, []byte("#!/bin/sh\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, ok := b.identified(); ok {
		t.Fatal("non-executable button accepted")
	}
	if err := os.Remove(b.HandlerPath); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(b.HandlerPath, 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, ok := b.identified(); ok {
		t.Fatal("FIFO accepted as button handler")
	}
}

func BenchmarkButtonAvailable(b *testing.B) {
	dir := b.TempDir()
	button := &Button{HandlerPath: filepath.Join(dir, "button"), ProfilePath: filepath.Join(dir, "hardware"), Executable: "/usr/local/bin/jeehost"}
	if err := os.WriteFile(button.HandlerPath, []byte("#!/bin/sh\n"+strings.Repeat("# manufacturer handler\n", 150)), 0700); err != nil {
		b.Fatal(err)
	}
	if err := os.WriteFile(button.ProfilePath, []byte("luna\n"), 0600); err != nil {
		b.Fatal(err)
	}
	if err := button.Ensure(); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if !button.Available() {
			b.Fatal("button unavailable")
		}
	}
}

func TestDetectedLunaRequiresHardwareForAutomaticRecovery(t *testing.T) {
	b, _ := automaticButton(t)
	if !b.DetectedLuna() {
		t.Fatal("factory Luna not detected")
	}
	if err := b.Ensure(); err != nil || !b.DetectedLuna() {
		t.Fatal("Jeehost hook changed factory identification", err)
	}
	if err := os.WriteFile(b.ProfilePath, []byte("luna\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if !b.DetectedLuna() {
		t.Fatal("confirmed factory hardware with explicit profile rejected")
	}
	if err := os.WriteFile(b.HandlerPath, []byte("#!/bin/sh\nexit 0\n"), 0755); err != nil {
		t.Fatal(err)
	}
	if !b.IsLuna() || b.DetectedLuna() {
		t.Fatal("manual button profile must not authorize automatic hardware resets")
	}
	for _, compatible := range []string{"jeedom,atlas", "raspberrypi,5-model-b", "jeedom,luna2", "rockchip,rk3328", ""} {
		if err := os.WriteFile(b.CompatiblePath, []byte(compatible+"\x00"), 0644); err != nil {
			t.Fatal(err)
		}
		if b.DetectedLuna() {
			t.Fatalf("unexpected Luna detection for %q", compatible)
		}
	}
	if err := os.WriteFile(b.CompatiblePath, []byte("jeedom,luna\x00rockchip,rk3328\x00"), 0644); err != nil {
		t.Fatal(err)
	}
	if !b.DetectedLuna() {
		t.Fatal("native Luna not detected")
	}
}

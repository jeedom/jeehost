package luna

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestButtonRequiresPositiveIdentityAndExistingHandler(t *testing.T) {
	dir := t.TempDir()
	b := &Button{HandlerPath: filepath.Join(dir, "button"), ProfilePath: filepath.Join(dir, "hardware"), Executable: "/usr/local/bin/jeego"}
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
	b := &Button{HandlerPath: filepath.Join(dir, "button"), ProfilePath: profile, Executable: "/usr/local/bin/jeego"}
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
	b := &Button{HandlerPath: filepath.Join(dir, "button"), ProfilePath: filepath.Join(dir, "hardware"), Executable: "/usr/local/bin/jeego"}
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
	button := &Button{HandlerPath: filepath.Join(dir, "button"), ProfilePath: filepath.Join(dir, "hardware"), Executable: "/usr/local/bin/jeego"}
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

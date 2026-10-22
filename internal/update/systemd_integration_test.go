package update

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

// Run only in the disposable Debian/systemd CI guest, never on a developer host.
func TestSystemdSelfUpdate(t *testing.T) {
	if os.Getenv("JEEGO_SYSTEMD_UPDATE_TEST") != "1" {
		t.Skip("requires the disposable systemd CI guest")
	}
	if os.Geteuid() != 0 {
		t.Fatal("root required in the disposable guest")
	}
	dir := os.Getenv("JEEGO_UPDATE_FIXTURES")
	if dir != "/opt/jeego-update-fixtures" {
		t.Fatal("unexpected CI fixture path")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, filepath.Join(dir, "jeego-old"), "install", "service")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("install old fixture: %v: %s", err, out)
	}
	archive, err := os.ReadFile(filepath.Join(dir, "jeego-new.tar.gz"))
	if err != nil {
		t.Fatal(err)
	}
	newVersion := os.Getenv("JEEGO_EXPECTED_VERSION")
	makeSource := func(version string, archive []byte) *fakeSource {
		name := "jeego_linux_" + runtime.GOARCH + ".tar.gz"
		sum := sha256.Sum256(archive)
		sums := []byte(fmt.Sprintf("%x  %s\n", sum, name))
		return &fakeSource{release: Release{Tag: "v" + version, Assets: []Asset{{ID: 1, Name: name, Size: int64(len(archive)), State: "uploaded"}, {ID: 2, Name: "SHA256SUMS", Size: int64(len(sums)), State: "uploaded"}}}, blobs: map[int64][]byte{1: archive, 2: sums}}
	}
	u := Default("", Stable)
	u.Source = makeSource(newVersion, archive)
	result, err := u.Run(ctx)
	if err != nil || !result.Updated || !result.Restarted {
		t.Fatal("installed service update failed", result, err)
	}
	if running, err := u.Service.Version(ctx); err != nil || running != newVersion {
		t.Fatal("new service version missing", running, err)
	}
	if old, err := BinaryVersion(ctx, BinaryPath+".previous"); err != nil || old != "0.1.0" {
		t.Fatal("old backup missing", old, err)
	}
	broken, err := os.ReadFile(filepath.Join(dir, "jeego-broken"))
	if err != nil {
		t.Fatal(err)
	}
	u.Source = makeSource("99.0.0", pack(t, broken))
	if _, err := u.Run(ctx); err == nil {
		t.Fatal("broken service accepted")
	}
	if running, err := u.Service.Version(ctx); err != nil || running != newVersion {
		t.Fatal("working service not restored", running, err)
	}
	if disk, err := BinaryVersion(ctx, BinaryPath); err != nil || disk != newVersion {
		t.Fatal("working binary not restored", disk, err)
	}
	t.Run("detached web update and rollback", func(t *testing.T) {
		testSystemdWebUpdate(t, ctx, dir, newVersion, archive, pack(t, broken), makeSource)
	})
}

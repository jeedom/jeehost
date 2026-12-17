package update

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/jeedom/jeehost/internal/lock"
	"github.com/jeedom/jeehost/internal/tasks"
)

type fakeSource struct {
	release                Release
	blobs                  map[int64][]byte
	latestCalls, downloads int
	download               func()
}

func (s *fakeSource) Latest(context.Context) (Release, error) { s.latestCalls++; return s.release, nil }
func (s *fakeSource) Download(ctx context.Context, a Asset, w io.Writer, limit int64) error {
	s.downloads++
	if s.download != nil {
		s.download()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	_, err := w.Write(s.blobs[a.ID])
	return err
}

type fakeService struct {
	active   bool
	running  string
	restarts int
	restart  func(context.Context) error
}

func (s *fakeService) Active(context.Context) (bool, error)    { return s.active, nil }
func (s *fakeService) Version(context.Context) (string, error) { return s.running, nil }
func (s *fakeService) Restart(ctx context.Context) error       { s.restarts++; return s.restart(ctx) }

var binaryOnce sync.Once
var testBinary []byte
var binaryError error
var archiveOnce sync.Once
var fixtureArchive []byte

func executable(t *testing.T) []byte {
	t.Helper()
	binaryOnce.Do(func() {
		p, err := os.Executable()
		if err != nil {
			binaryError = err
			return
		}
		testBinary, binaryError = os.ReadFile(p)
	})
	if binaryError != nil {
		t.Fatal(binaryError)
	}
	return testBinary
}
func pack(t *testing.T, body []byte) []byte {
	t.Helper()
	var b bytes.Buffer
	gz := gzip.NewWriter(&b)
	tr := tar.NewWriter(gz)
	if err := tr.WriteHeader(&tar.Header{Name: "jeehost", Mode: 0755, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
		t.Fatal(err)
	}
	if _, err := tr.Write(body); err != nil {
		t.Fatal(err)
	}
	if err := tr.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func fixture(t *testing.T) (Updater, *fakeSource, *fakeService) {
	t.Helper()
	d := t.TempDir()
	target := filepath.Join(d, "jeehost")
	if err := os.WriteFile(target, []byte("old binary"), 0755); err != nil {
		t.Fatal(err)
	}
	archiveOnce.Do(func() { fixtureArchive = pack(t, executable(t)) })
	archive := bytes.Clone(fixtureArchive)
	name := "jeehost_linux_" + runtime.GOARCH + ".tar.gz"
	sum := sha256.Sum256(archive)
	sums := []byte(fmt.Sprintf("%x  %s\n", sum, name))
	source := &fakeSource{release: Release{Tag: "v0.1.1", Assets: []Asset{{ID: 1, Name: name, Size: int64(len(archive)), State: "uploaded"}, {ID: 2, Name: "SHA256SUMS", Size: int64(len(sums)), State: "uploaded"}}}, blobs: map[int64][]byte{1: archive, 2: sums}}
	svc := &fakeService{active: true, running: "0.1.0"}
	u := Updater{Source: source, Service: svc, Target: target, StateDir: filepath.Join(d, "state"), RuntimeDir: filepath.Join(d, "run"), Arch: runtime.GOARCH, ReadVersion: func(ctx context.Context, p string) (string, error) {
		b, err := os.ReadFile(p)
		if err != nil {
			return "", err
		}
		if string(b) == "old binary" {
			return "0.1.0", nil
		}
		if bytes.Equal(b, executable(t)) {
			return "0.1.1", nil
		}
		return "", errors.New("bad binary")
	}}
	svc.restart = func(ctx context.Context) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		v, err := u.ReadVersion(ctx, target)
		if err != nil {
			return err
		}
		svc.running = v
		return nil
	}
	return u, source, svc
}

func TestUpdateVerifiesAndReplacesBeforeRestart(t *testing.T) {
	u, source, svc := fixture(t)
	config := filepath.Join(filepath.Dir(u.Target), "config.json")
	if err := os.WriteFile(config, []byte("keep config"), 0600); err != nil {
		t.Fatal(err)
	}
	result, err := u.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !result.Updated || !result.Restarted || svc.running != "0.1.1" || svc.restarts != 1 || source.latestCalls != 1 {
		t.Fatalf("unexpected update: %+v %+v", result, svc)
	}
	previous, _ := os.ReadFile(u.Target + ".previous")
	if string(previous) != "old binary" {
		t.Fatal("backup missing")
	}
	info, err := os.Stat(u.Target)
	if err != nil || info.Mode().Perm() != 0755 {
		t.Fatal("binary permissions changed", info, err)
	}
	data, _ := os.ReadFile(config)
	if string(data) != "keep config" {
		t.Fatal("configuration modified")
	}
	items, err := tasks.New(u.StateDir, u.RuntimeDir).List()
	if err != nil || len(items) != 1 || items[0].Status != "succeeded" || items[0].Kind != "self-update" {
		t.Fatal(items, err)
	}
	result, err = u.Run(context.Background())
	if err != nil || result.Updated || svc.restarts != 1 {
		t.Fatal("already current version replaced", result, err)
	}
}

func TestReturnToStableKeepsNewerBetaAndOffersItsStableSuccessor(t *testing.T) {
	u, source, svc := fixture(t)
	u.ReadVersion = func(context.Context, string) (string, error) { return "0.3.0-beta.1", nil }
	source.release.Tag = "v0.2.1"
	r, err := u.Run(context.Background())
	if err != nil || r.Available || r.Updated || source.downloads != 0 || svc.restarts != 0 {
		t.Fatal("return to stable downgraded the installed beta", r, err)
	}
	source.release.Tag = "v0.3.0"
	r, err = u.Check(context.Background())
	if err != nil || !r.Available || r.Latest != "0.3.0" {
		t.Fatal("stable successor of beta not offered", r, err)
	}
}

func TestFailedVerificationNeverStopsServiceOrReplacesBinary(t *testing.T) {
	u, source, svc := fixture(t)
	source.blobs[2] = []byte("0000000000000000000000000000000000000000000000000000000000000000  jeehost_linux_" + runtime.GOARCH + ".tar.gz\n")
	if _, err := u.Run(context.Background()); err == nil || !strings.Contains(err.Error(), "SHA-256") {
		t.Fatal("checksum mismatch accepted", err)
	}
	b, _ := os.ReadFile(u.Target)
	if string(b) != "old binary" || svc.restarts != 0 {
		t.Fatal("existing installation changed")
	}
	if _, err := os.Stat(u.Target + ".previous"); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("backup created before validation")
	}
}

func TestFailedStartupRestoresPreviousBinaryEvenAfterCancellation(t *testing.T) {
	u, _, svc := fixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	svc.restart = func(ctx context.Context) error {
		if svc.restarts == 1 {
			cancel()
			return errors.New("new service failure")
		}
		if ctx.Err() != nil {
			return errors.New("recovery inherited cancellation")
		}
		v, err := u.ReadVersion(ctx, u.Target)
		svc.running = v
		return err
	}
	if _, err := u.Run(ctx); err == nil || !strings.Contains(err.Error(), "ancien binaire restauré") {
		t.Fatal("rollback missing", err)
	}
	b, _ := os.ReadFile(u.Target)
	if string(b) != "old binary" || svc.restarts != 2 || svc.running != "0.1.0" {
		t.Fatal("rollback failed", svc)
	}
	items, err := tasks.New(u.StateDir, u.RuntimeDir).List()
	if err != nil || items[0].Status != "failed" {
		t.Fatal("failure not retained", items, err)
	}
}

func TestStoppedServiceStaysStoppedAndInterruptedRestartCanResume(t *testing.T) {
	u, _, svc := fixture(t)
	svc.active = false
	if result, err := u.Run(context.Background()); err != nil || !result.Updated || result.Restarted || svc.restarts != 0 {
		t.Fatal(result, err)
	}
	// Simulate a crash just after atomic replacement, before restarting the old daemon.
	svc.active = true
	result, err := u.Run(context.Background())
	if err != nil || result.Updated || !result.Restarted || svc.running != "0.1.1" {
		t.Fatal("interrupted restart not reconciled", result, err)
	}
}

func TestLockAndNoDowngrade(t *testing.T) {
	u, source, svc := fixture(t)
	l, err := lock.Acquire(filepath.Join(u.RuntimeDir, "operation.lock"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := u.Run(context.Background()); !errors.Is(err, lock.ErrBusy) {
		t.Fatal("concurrent mutation accepted", err)
	}
	l.Close()
	source.release.Tag = "v0.0.9"
	if result, err := u.Run(context.Background()); err != nil || result.Updated || source.downloads != 0 || svc.restarts != 0 {
		t.Fatal("downgrade attempted", result, err)
	}
}

func TestRejectWrongArchitectureAndUnsafeArchive(t *testing.T) {
	d := t.TempDir()
	f := filepath.Join(d, "binary")
	if err := os.WriteFile(f, executable(t), 0755); err != nil {
		t.Fatal(err)
	}
	other := "arm64"
	if runtime.GOARCH == "arm64" {
		other = "amd64"
	}
	if err := checkELF(f, other); err == nil {
		t.Fatal("wrong architecture accepted")
	}
	var b bytes.Buffer
	gz := gzip.NewWriter(&b)
	tr := tar.NewWriter(gz)
	tr.WriteHeader(&tar.Header{Name: "../jeehost", Typeflag: tar.TypeReg, Size: 1, Mode: 0755})
	tr.Write([]byte("x"))
	tr.Close()
	gz.Close()
	archive := filepath.Join(d, "bad.tar.gz")
	if err := os.WriteFile(archive, b.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := extract(archive, d, runtime.GOARCH); err == nil {
		t.Fatal("unsafe archive accepted")
	}
}

func TestVersionOrdering(t *testing.T) {
	ordered := []string{"0.1.0-alpha", "0.1.0-alpha.1", "0.1.0-alpha.beta", "0.1.0-beta", "0.1.0-beta.2", "0.1.0-beta.11", "0.1.0-rc.1", "0.1.0", "0.1.1", "0.2.0", "1.0.0"}
	for i := range ordered {
		for j := range ordered {
			cmp, err := compare(ordered[i], ordered[j])
			if err != nil || (cmp < 0) != (i < j) || (cmp > 0) != (i > j) {
				t.Fatal(ordered[i], ordered[j], cmp, err)
			}
		}
	}
	if n, err := compare("0.1.1+build.1", "0.1.1+build.2"); err != nil || n != 0 {
		t.Fatal(n, err)
	}
	for _, v := range []string{"", "v1.0.0", "01.0.0", "1.0.0-01", "1.0.0+", "1.0.0-dev/evil", "1.2", "1.0.0+metadata+bad"} {
		if _, err := parseVersion(v); err == nil {
			t.Fatal("invalid version accepted", v)
		}
	}
}

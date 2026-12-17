package update

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jeedom/jeehost/internal/atomicfile"
	"github.com/jeedom/jeehost/internal/lock"
	"github.com/jeedom/jeehost/internal/tasks"
)

type fakeLauncher struct {
	busy        bool
	calls       int
	err         error
	id, version string
}

func (f *fakeLauncher) Busy(context.Context) (bool, error) { return f.busy, nil }
func (f *fakeLauncher) Launch(ctx context.Context, id, version string) error {
	f.calls++
	f.id, f.version = id, version
	if f.err != nil {
		return f.err
	}
	f.busy = true
	return ctx.Err()
}

func controller(t *testing.T) (*WebController, *fakeLauncher) {
	t.Helper()
	d := t.TempDir()
	l := &fakeLauncher{}
	c := NewWebController(tasks.New(filepath.Join(d, "state"), filepath.Join(d, "run")), "")
	c.Launcher = l
	c.CheckVersion = func(context.Context, Channel) (Result, error) {
		return Result{Current: "0.1.1", Latest: "0.1.2", Available: true}, nil
	}
	return c, l
}
func checked(t *testing.T, c *WebController) {
	t.Helper()
	if err := c.Check(context.Background(), Stable); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(time.Second)
	for c.Status().State == "checking" {
		if time.Now().After(deadline) {
			t.Fatal("check did not complete")
		}
		time.Sleep(time.Millisecond)
	}
}

func TestWebUpdateCheckAndLaunchAreSerialized(t *testing.T) {
	c, l := controller(t)
	release := make(chan struct{})
	c.CheckVersion = func(ctx context.Context, channel Channel) (Result, error) {
		<-release
		return Result{Current: "0.1.1", Latest: "0.1.2", Available: true}, ctx.Err()
	}
	if err := c.Check(context.Background(), Stable); err != nil {
		t.Fatal(err)
	}
	if err := c.Check(context.Background(), Stable); !errors.Is(err, lock.ErrBusy) {
		t.Fatal("parallel check accepted", err)
	}
	close(release)
	for c.Status().State == "checking" {
		time.Sleep(time.Millisecond)
	}
	if _, err := c.Start(context.Background(), "0.1.3", Stable); err == nil {
		t.Fatal("unchecked version accepted")
	}
	op, err := lock.Acquire(c.Tasks.LockPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Start(context.Background(), "0.1.2", Stable); !errors.Is(err, lock.ErrBusy) {
		t.Fatal("CLI conflict accepted", err)
	}
	op.Close()
	r, err := c.Start(context.Background(), "0.1.2", Stable)
	if err != nil || r.Status != "starting" || l.id != r.ID || l.version != "0.1.2" {
		t.Fatal(r, err, l)
	}
	if _, err := c.Start(context.Background(), "0.1.2", Stable); !errors.Is(err, lock.ErrBusy) || l.calls != 1 {
		t.Fatal("double click accepted", err, l.calls)
	}
	if err := runWorker(context.Background(), c.ReceiptPath, r.ID, r.Version, func(context.Context, Channel) error { return nil }); err != nil {
		t.Fatal(err)
	}
	s := c.Status()
	if s.Worker == nil || s.Worker.Status != "succeeded" || s.Worker.FinishedAt == nil {
		t.Fatal("worker result not durable", s)
	}
}

func TestWebUpdateErrorsAndCorruptReceiptArePreserved(t *testing.T) {
	c, l := controller(t)
	checked(t, c)
	l.err = errors.New("launch failed")
	if _, err := c.Start(context.Background(), "0.1.2", Stable); err == nil {
		t.Fatal("launch failure ignored")
	}
	if s := c.Status(); s.Worker == nil || s.Worker.Status != "failed" || s.Worker.Error != "launch failed" {
		t.Fatal(s)
	}
	broken := []byte("{broken")
	if err := os.WriteFile(c.ReceiptPath, broken, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Start(context.Background(), "0.1.2", Stable); err == nil {
		t.Fatal("corrupt receipt overwritten")
	}
	got, _ := os.ReadFile(c.ReceiptPath)
	if string(got) != string(broken) || c.Status().Enabled {
		t.Fatal("invalid receipt hidden")
	}
}

func TestCheckFailureAndWorkerFailureRemainVisible(t *testing.T) {
	c, l := controller(t)
	c.CheckVersion = func(context.Context, Channel) (Result, error) { return Result{}, errors.New("GitHub inaccessible") }
	checked(t, c)
	if c.Status().State != "error" || c.Status().Error != "GitHub inaccessible" {
		t.Fatal(c.Status())
	}
	c.CheckVersion = func(context.Context, Channel) (Result, error) { return Result{Latest: "0.1.2", Available: true}, nil }
	checked(t, c)
	r, err := c.Start(context.Background(), "0.1.2", Stable)
	if err != nil {
		t.Fatal(err)
	}
	called := false
	if err := runWorker(context.Background(), c.ReceiptPath, "wrong", r.Version, func(context.Context, Channel) error { called = true; return nil }); err == nil || called {
		t.Fatal("wrong worker accepted")
	}
	if err := runWorker(context.Background(), c.ReceiptPath, r.ID, r.Version, func(context.Context, Channel) error { return errors.New("download failed") }); err == nil {
		t.Fatal("worker failure hidden")
	}
	l.busy = false
	if s := c.Status(); s.Worker.Status != "failed" || s.Worker.Error != "download failed" {
		t.Fatal(s)
	}
}

func TestOrphanedWorkerIsReportedAndVersionChecksExpire(t *testing.T) {
	c, _ := controller(t)
	checked(t, c)
	c.mu.Lock()
	old := time.Now().Add(-16 * time.Minute)
	c.state.CheckedAt = &old
	c.mu.Unlock()
	if _, err := c.Start(context.Background(), "0.1.2", Stable); err == nil {
		t.Fatal("stale check accepted")
	}
	r := WorkerRequest{SchemaVersion: 1, ID: strings.Repeat("a", 32), Version: "0.1.2", StartedAt: time.Now().Add(-time.Minute), Status: "running"}
	if err := atomicfile.WriteJSON(c.ReceiptPath, r); err != nil {
		t.Fatal(err)
	}
	if s := c.Status(); s.Worker.Status != "failed" || !strings.Contains(s.Worker.Error, "interrompu") {
		t.Fatal(s)
	}
}

func TestDetachedServiceHasNoDependencyOnWebService(t *testing.T) {
	args := detachedArgs(strings.Repeat("a", 32), "0.1.2")
	for _, a := range args {
		if a == "--scope" || a == "--wait" || a == "--pipe" || a == "--pty" || strings.Contains(a, "PartOf=") || strings.Contains(a, "BindsTo=") {
			t.Fatal("worker tied to parent", a)
		}
	}
	if !reflect.DeepEqual(args[len(args)-6:], []string{BinaryPath, "_update-worker", "--request-id", strings.Repeat("a", 32), "--expected-version", "0.1.2"}) {
		t.Fatal(args)
	}
}

func TestWebTokenFileDoesNotUseServiceEnvironment(t *testing.T) {
	t.Setenv("JEEHOST_GITHUB_TOKEN", "environment-secret")
	p := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(p, []byte("file-secret"), 0600); err != nil {
		t.Fatal(err)
	}
	token, err := ReadTokenFile(p)
	if err != nil || token != "file-secret" {
		t.Fatal("worker credential source differs from check", err)
	}
}

func TestExpectedWebReleaseIsPinnedBeforeDownload(t *testing.T) {
	u, source, svc := fixture(t)
	u.ExpectedVersion = "0.1.2"
	if _, err := u.Run(context.Background()); err == nil || !strings.Contains(err.Error(), "release a changé") {
		t.Fatal("changed release accepted", err)
	}
	if source.downloads != 0 || svc.restarts != 0 {
		t.Fatal("download or mutation started before validation")
	}
}

func TestWebBetaChannelPersistsAndWorkerKeepsCheckedChannel(t *testing.T) {
	c, _ := controller(t)
	c.CheckVersion = func(ctx context.Context, channel Channel) (Result, error) {
		if channel != Beta {
			t.Error("beta check used another channel", channel)
		}
		return Result{Current: "0.2.1", Latest: "0.3.0-beta.1", Available: true}, nil
	}
	if err := c.Check(context.Background(), Beta); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(time.Second)
	for c.Status().State == "checking" && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if s := c.Status(); s.Channel != Beta || s.State != "available" {
		t.Fatal(s)
	}
	if _, err := c.Start(context.Background(), "0.3.0-beta.1", Stable); err == nil {
		t.Fatal("stale tab with another channel accepted")
	}
	r, err := c.Start(context.Background(), "0.3.0-beta.1", Beta)
	if err != nil || r.Channel != Beta {
		t.Fatal(r, err)
	}
	restarted := NewWebController(c.Tasks, "")
	if s := restarted.Status(); s.Channel != Beta || s.State != "idle" {
		t.Fatal("channel not restored after restart", s)
	}
	if err := SaveChannel(filepath.Dir(c.Tasks.Dir), filepath.Dir(c.Tasks.LockPath), Stable); err != nil {
		t.Fatal(err)
	}
	if s := c.Status(); s.Channel != Stable || s.State != "idle" || s.Result.Available {
		t.Fatal("CLI channel change did not invalidate check", s)
	}
	if _, err := c.Start(context.Background(), r.Version, Beta); err == nil {
		t.Fatal("outdated channel check accepted")
	}
	if err := runWorker(context.Background(), c.ReceiptPath, r.ID, r.Version, func(ctx context.Context, channel Channel) error {
		if channel != Beta {
			t.Error("worker followed changed preference instead of confirmed release", channel)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

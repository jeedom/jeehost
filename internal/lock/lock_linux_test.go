package lock

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestAcrossProcesses(t *testing.T) {
	if p := os.Getenv("JEEHOST_LOCK_TEST"); p != "" {
		l, err := Acquire(p)
		if err == nil {
			l.Close()
			t.Fatal("child acquired parent lock")
		}
		if !errors.Is(err, ErrBusy) {
			t.Fatal(err)
		}
		return
	}
	p := filepath.Join(t.TempDir(), "lock")
	l, err := Acquire(p)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestAcrossProcesses$")
	cmd.Env = append(os.Environ(), "JEEHOST_LOCK_TEST="+p)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	next, err := Acquire(p)
	if err != nil {
		t.Fatal(err)
	}
	next.Close()
	if err := os.Symlink(p, p+".link"); err != nil {
		t.Fatal(err)
	}
	if _, err := Acquire(p + ".link"); err == nil {
		t.Fatal("symlink lock accepted")
	}
}

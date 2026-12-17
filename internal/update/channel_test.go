package update

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/jeedom/jeehost/internal/lock"
)

func TestChannelDefaultPersistenceValidationAndLock(t *testing.T) {
	state, runtime := t.TempDir(), t.TempDir()
	if c, err := ReadChannel(state); err != nil || c != Stable {
		t.Fatal(c, err)
	}
	for _, want := range []Channel{Beta, Stable} {
		if err := SaveChannel(state, runtime, want); err != nil {
			t.Fatal(err)
		}
		if c, err := ReadChannel(state); err != nil || c != want {
			t.Fatal(c, err)
		}
	}
	if err := SaveChannel(state, runtime, "nightly"); err == nil {
		t.Fatal("invalid channel saved")
	}
	l, err := lock.Acquire(filepath.Join(runtime, "operation.lock"))
	if err != nil {
		t.Fatal(err)
	}
	if err := SaveChannel(state, runtime, Beta); !errors.Is(err, lock.ErrBusy) {
		t.Fatal("preference changed during operation", err)
	}
	l.Close()
	for _, data := range []string{`{broken`, `{}`, `{"channel":"nightly"}`} {
		path := filepath.Join(state, "update-channel.json")
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := ReadChannel(state); err == nil {
			t.Fatal("invalid preference accepted", data)
		}
		got, _ := os.ReadFile(path)
		if string(got) != data {
			t.Fatal("invalid preference overwritten")
		}
	}
}

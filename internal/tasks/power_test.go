package tasks

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeedom/jeehost/internal/atomicfile"
)

func TestPendingHostPowerBlocksOtherWorkAndExpires(t *testing.T) {
	root := t.TempDir()
	m := New(filepath.Join(root, "state"), filepath.Join(root, "run"))
	if _, err := m.Run(context.Background(), "host-reboot", m.PowerWork("reboot", func(context.Context, string) error { return nil })); err != nil {
		t.Fatal(err)
	}
	if p, err := m.PendingPower(); err != nil || p == nil || p.Action != "reboot" {
		t.Fatal(p, err)
	}
	called := false
	work := func(context.Context, *Progress) error { called = true; return nil }
	if _, err := m.Run(context.Background(), "host-update", work); err == nil || called {
		t.Fatal("work started during pending reboot")
	}
	atomicfile.WriteJSON(m.powerPath(), PowerRequest{Action: "reboot", ExpiresAt: time.Now().Add(-time.Second)})
	if _, err := m.Run(context.Background(), "diagnostic", work); err != nil || !called {
		t.Fatal("expired reboot still blocks", err)
	}
}
func TestFailedHostPowerReleasesLease(t *testing.T) {
	root := t.TempDir()
	m := New(filepath.Join(root, "state"), filepath.Join(root, "run"))
	if _, err := m.Run(context.Background(), "host-poweroff", m.PowerWork("poweroff", func(context.Context, string) error { return errors.New("systemd failed") })); err == nil {
		t.Fatal("failure hidden")
	}
	if p, err := m.PendingPower(); err != nil || p != nil {
		t.Fatal("failed request blocks operations", p, err)
	}
}

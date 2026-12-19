package provision

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jeedom/jeehost/internal/atomicfile"
)

func TestUnattendedCalendar(t *testing.T) {
	id := make([]byte, 16)
	for i := range 644 {
		binary.BigEndian.PutUint32(id, uint32(i))
		binary.BigEndian.PutUint32(id[4:], uint32(i))
		hour := i % 23
		if hour >= 2 {
			hour++
		}
		for frequency, date := range map[string]string{
			"daily":   "*-*-*",
			"weekly":  []string{"Mon", "Tue", "Wed", "Thu", "Fri", "Sat", "Sun"}[i%7],
			"monthly": fmt.Sprintf("*-*-%02d", i%28+1),
		} {
			want := fmt.Sprintf("%s %02d:00:00", date, hour)
			if got := unattendedCalendar(frequency, id); got != want {
				t.Fatal(got, want)
			}
		}
	}
}

func TestUnattendedFrequencyOverride(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	path := filepath.Join(root, unattendedTimer)
	image := filepath.Join(root, "usr/share/jeehost-image/image.json")
	if err := atomicfile.WriteJSON(image, map[string]string{"unattended_frequency": "monthly"}); err != nil {
		t.Fatal(err)
	}
	calls := 0
	fail := ""
	m := Maintainer{Root: root, Run: func(_ context.Context, name string, args ...string) ([]byte, error) {
		switch name {
		case "apt-config":
			return []byte("Upgrade='1'\nLists='1'"), nil
		case "systemd-id128":
			return []byte("0000001b000000020000000000000000\n"), nil
		case "systemctl":
			action := strings.Join(args, " ")
			if action != "daemon-reload" && action != "try-restart apt-daily-upgrade.timer" {
				t.Fatal(action)
			}
			calls++
			if action == fail {
				fail = ""
				return nil, errors.New("failed")
			}
		default:
			t.Fatal(name, args)
		}
		return nil, nil
	}}
	if m.SetUnattendedFrequency(ctx, "fortnightly") == nil || calls != 0 {
		t.Fatal("invalid schedule accepted")
	}
	fail = "daemon-reload"
	if m.SetUnattendedFrequency(ctx, "daily") == nil || m.unattendedFrequency(true) != "monthly" {
		t.Fatal("missing initial rollback")
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	for frequency, calendar := range map[string]string{"monthly": "*-*-28", "weekly": "Sun", "daily": "*-*-*"} {
		if err := m.SetUnattendedFrequency(ctx, frequency); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(path)
		if err != nil || !strings.Contains(string(data), "OnCalendar=\nOnCalendar="+calendar+" 03:00:00\n") || !strings.Contains(string(data), "FixedRandomDelay=yes") || !strings.Contains(string(data), "Persistent=yes") {
			t.Fatal(string(data), err)
		}
		if m.unattendedFrequency(false) != frequency || m.unattendedFrequency(true) != frequency {
			t.Fatal("schedule lost")
		}
		before := calls
		if err := m.SetUnattendedFrequency(ctx, frequency); err != nil || calls != before {
			t.Fatal("not idempotent", err)
		}
	}
	if err := m.SetUnattendedFrequency(ctx, "weekly"); err != nil {
		t.Fatal(err)
	}
	fail = "try-restart apt-daily-upgrade.timer"
	if m.SetUnattendedFrequency(ctx, "daily") == nil || m.unattendedFrequency(true) != "weekly" {
		t.Fatal("failed to restore weekly schedule")
	}
	old := time.Now().AddDate(0, 0, -23)
	for _, stamp := range []string{"update-stamp", "upgrade-stamp"} {
		p := filepath.Join(root, "var/lib/apt/periodic", stamp)
		if err := atomicfile.Write(p, nil, 0644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, old, old); err != nil {
			t.Fatal(err)
		}
	}
	if status, err := m.UnattendedHealth(ctx); err != nil || status.RunOverdue || !status.ListsOverdue {
		t.Fatal(status, err)
	}
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	fail = "try-restart apt-daily-upgrade.timer"
	if m.SetUnattendedFrequency(ctx, "monthly") == nil {
		t.Fatal("expected systemd error")
	}
	if status, err := m.UnattendedHealth(ctx); err != nil || !status.RunOverdue {
		t.Fatal(status, err)
	}
}

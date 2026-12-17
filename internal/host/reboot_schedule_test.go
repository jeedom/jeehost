package host

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeedom/jeehost/internal/atomicfile"
	"github.com/jeedom/jeehost/internal/lock"
	"github.com/jeedom/jeehost/internal/tasks"
)

func TestNextScheduledRebootUsesHostCalendar(t *testing.T) {
	location, err := time.LoadLocation("Europe/Paris")
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name, frequency, hour, after, want string
		day                                int
	}{
		{"daily", "daily", "03:00", "2026-12-01T04:00:00+01:00", "2026-12-02T03:00:00+01:00", 0},
		{"weekly", "weekly", "03:00", "2026-12-06T03:00:00+01:00", "2026-12-13T03:00:00+01:00", 7},
		{"short month", "monthly", "03:00", "2027-01-31T04:00:00+01:00", "2027-02-28T03:00:00+01:00", 31},
		{"leap month", "monthly", "03:00", "2028-02-01T00:00:00+01:00", "2028-02-29T03:00:00+01:00", 31},
		{"new year", "monthly", "03:00", "2026-12-31T04:00:00+01:00", "2027-01-31T03:00:00+01:00", 31},
		{"spring clock gap", "daily", "02:30", "2026-03-29T01:00:00+01:00", "2026-03-29T03:00:00+02:00", 0},
		{"fall first hour", "daily", "02:30", "2026-10-25T01:00:00+02:00", "2026-10-25T02:30:00+02:00", 0},
		{"fall repeated hour", "daily", "02:30", "2026-10-25T02:01:00+01:00", "2026-10-26T02:30:00+01:00", 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			state := rebootScheduleState{Settings: RebootSchedule{true, test.frequency, test.day, test.hour}}
			after, err := time.Parse(time.RFC3339, test.after)
			if err != nil {
				t.Fatal(err)
			}
			if got := state.next(after, location).Format(time.RFC3339); got != test.want {
				t.Errorf("next reboot = %s, want %s", got, test.want)
			}
		})
	}
}

func TestRebootScheduleReusesLockAndRecordsAttemptBeforePower(t *testing.T) {
	root := t.TempDir()
	for _, path := range []string{"etc", "run/systemd/system"} {
		if err := os.MkdirAll(filepath.Join(root, path), 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("/usr/share/zoneinfo/Europe/Paris", filepath.Join(root, "etc/localtime")); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	manager := tasks.New(filepath.Join(root, "state"), filepath.Join(root, "run"))
	controller := &Controller{Root: root}
	scheduler := NewRebootScheduler(controller, manager)
	status, err := scheduler.Summary()
	if err != nil || status.Settings.Enabled || status.NextAt != nil || status.Timezone != "" || status.ClockError != "" {
		t.Fatal(status, err)
	}

	state := rebootScheduleState{
		Schema: 1, Settings: RebootSchedule{true, "daily", 0, "02:30"},
		ChangedAt: time.Date(2026, 10, 20, 1, 0, 0, 0, time.UTC),
	}
	if err := atomicfile.WriteJSON(scheduler.path, state); err != nil {
		t.Fatal(err)
	}
	calls := 0
	controller.Run = func(_ context.Context, command string, args ...string) ([]byte, error) {
		calls++
		if command != "systemd-run" || args[len(args)-1] != "reboot" {
			t.Errorf("unexpected power command %s %v", command, args)
		}
		attempt, err := scheduler.load()
		if err != nil || attempt.LastAttempt != "2026-10-25" {
			t.Errorf("attempt not persisted before power command: %+v %v", attempt, err)
		}
		return nil, errors.New("systemd failure")
	}

	clock := func() time.Time { return time.Date(2026, 10, 25, 0, 30, 5, 0, time.UTC) }
	scheduler.Blocked = func() bool { return true }
	if err := scheduler.tick(ctx, clock); err != nil {
		t.Fatal(err)
	}
	scheduler.Blocked = nil

	held, err := lock.Acquire(manager.LockPath)
	if err != nil {
		t.Fatal(err)
	}
	err = scheduler.tick(ctx, clock)
	held.Close()
	if !errors.Is(err, lock.ErrBusy) {
		t.Fatal("scheduled work did not respect the common lock", err)
	}
	if err := scheduler.tick(ctx, clock); err != nil {
		t.Fatal(err)
	}
	manager.Wait()

	restarted := NewRebootScheduler(controller, manager)
	if err := restarted.tick(ctx, clock); err != nil {
		t.Fatal(err)
	}
	if err := restarted.tick(ctx, func() time.Time { return clock().Add(time.Hour) }); err != nil {
		t.Fatal(err)
	}
	if err := restarted.tick(ctx, func() time.Time { return clock().AddDate(0, 0, 1).Add(time.Hour + time.Minute) }); err != nil {
		t.Fatal(err)
	}
	manager.Wait()
	if calls != 1 {
		t.Fatalf("power command count = %d, want 1", calls)
	}
	items, err := manager.List()
	if err != nil || len(items) != 1 || items[0].Kind != "host-reboot-scheduled" || items[0].Status != "failed" {
		t.Fatal(items, err)
	}
}

func TestNewScheduleDoesNotRebootInAlreadyStartedMinute(t *testing.T) {
	now := time.Date(2026, 12, 1, 3, 0, 15, 0, time.UTC)
	state := rebootScheduleState{Settings: RebootSchedule{true, "daily", 0, "03:00"}, ChangedAt: now}
	got := state.next(now.Truncate(time.Minute).Add(-time.Nanosecond), time.UTC)
	if !got.Equal(now.Truncate(time.Minute).AddDate(0, 0, 1)) {
		t.Fatal(got)
	}
}

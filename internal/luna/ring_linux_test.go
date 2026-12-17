package luna

import (
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"testing/synctest"
	"time"
)

func TestRingTransitionsAndPartialWrite(t *testing.T) {
	ring := &Ring{dir: t.TempDir()}
	segment := func(i int) string { return filepath.Join(ring.dir, "luna:rgb:ring"+strconv.Itoa(i)) }
	for i := 0; i < 6; i++ {
		if err := os.Mkdir(segment(i), 0700); err != nil {
			t.Fatal(err)
		}
		for attr, value := range map[string]string{"multi_intensity": "8 8 0", "trigger": "timer", "max_brightness": "50\n", "brightness": "0"} {
			if err := os.WriteFile(filepath.Join(segment(i), attr), []byte(value), 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	check := func(attr, want string) {
		t.Helper()
		for i := 0; i < 6; i++ {
			got, err := os.ReadFile(filepath.Join(segment(i), attr))
			if err != nil || string(got) != want {
				t.Fatalf("ring%d/%s = %q, want %q, err %v", i, attr, got, want, err)
			}
		}
	}
	show := func(state RingState) { ring.Show(state, slog.Default()) }
	show(SolidBlue)
	check("multi_intensity", "0 0 8")
	check("trigger", "none")
	check("brightness", "50\n")
	show(SolidGreen)
	check("multi_intensity", "0 8 0")
	check("trigger", "none")
	check("brightness", "50\n")
	// A late or lost segment must not leave part of the ring in the wrong color.
	last := segment(5)
	if err := os.Rename(last, last+".absent"); err != nil {
		t.Fatal(err)
	}
	show(SolidRed)
	if err := os.Rename(last+".absent", last); err != nil {
		t.Fatal(err)
	}
	show(SolidGreen)
	check("multi_intensity", "0 8 0")
	show(SolidRed)
	check("multi_intensity", "8 0 0")
	check("trigger", "none")
	show(RingOff)
	check("brightness", "0")
	show(SolidGreen)
	check("trigger", "none")
	// A subsequent observation of the same state leaves external adjustments alone.
	attr := filepath.Join(segment(0), "multi_intensity")
	if err := os.WriteFile(attr, []byte("1 2 3"), 0600); err != nil {
		t.Fatal(err)
	}
	show(SolidGreen)
	if got, err := os.ReadFile(attr); err != nil || string(got) != "1 2 3" {
		t.Fatalf("unchanged observation rewrote the ring: %q, %v", got, err)
	}
}

func testRing(t *testing.T) *Ring {
	t.Helper()
	r := &Ring{dir: t.TempDir()}
	for i := range segments {
		dir := filepath.Join(r.dir, "luna:rgb:ring"+strconv.Itoa(i))
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		for attr, value := range map[string]string{"max_brightness": "50", "multi_intensity": "8 8 0", "brightness": "0", "trigger": "timer"} {
			if err := os.WriteFile(filepath.Join(dir, attr), []byte(value), 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	return r
}

func TestRingDisplaysSixInstallationStagesThenWaitsForHealth(t *testing.T) {
	r := testRing(t)
	r.Show(SolidGreen, slog.Default()) // A service restart can begin with all six LEDs lit.
	r.Show(JeehostStarting, slog.Default())
	for i := range segments {
		dir := filepath.Join(r.dir, "luna:rgb:ring"+strconv.Itoa(i))
		if i >= 3 {
			if got, err := os.ReadFile(filepath.Join(dir, "brightness")); err != nil || string(got) != "0" {
				t.Fatalf("boot ring%d brightness = %q, err %v", i, got, err)
			}
			continue
		}
		trigger := "none"
		if i == 2 {
			trigger = "timer"
		}
		for attr, want := range map[string]string{"multi_intensity": "12 5 0", "trigger": trigger} {
			if got, err := os.ReadFile(filepath.Join(dir, attr)); err != nil || string(got) != want {
				t.Fatalf("boot ring%d/%s = %q, want %q, err %v", i, attr, got, want, err)
			}
		}
		if i < 2 {
			if got, err := os.ReadFile(filepath.Join(dir, "brightness")); err != nil || string(got) != "50" {
				t.Fatalf("boot ring%d brightness = %q, err %v", i, got, err)
			}
		}
	}
	for _, tc := range []struct{ percent, fixed int }{
		{0, 0}, {16, 0}, {17, 1}, {33, 1}, {34, 2}, {50, 3}, {67, 4}, {84, 5}, {99, 5}, {100, 5},
	} {
		r.ShowPull(tc.percent, slog.Default())
		for i, state := range r.applied {
			want := RingOff
			if i < tc.fixed {
				want = SolidGreen
			} else if i == tc.fixed {
				want = BlinkGreen
			}
			if state != want {
				t.Fatalf("%d%% ring%d = %v, want %v", tc.percent, i, state, want)
			}
			dir := filepath.Join(r.dir, "luna:rgb:ring"+strconv.Itoa(i))
			if want != RingOff {
				if color, err := os.ReadFile(filepath.Join(dir, "multi_intensity")); err != nil || string(color) != "0 8 0" {
					t.Fatalf("ring%d pull color = %q, err %v", i, color, err)
				}
			}
			attr, value := "trigger", "timer"
			if want == SolidGreen {
				value = "none"
			} else if want == RingOff {
				attr, value = "brightness", "0"
			}
			data, err := os.ReadFile(filepath.Join(dir, attr))
			if err != nil || string(data) != value {
				t.Fatal(i, attr, string(data), err)
			}
		}
	}
	synctest.Test(t, func(t *testing.T) {
		defer r.Close()
		checkAll := func(brightness string) {
			t.Helper()
			synctest.Wait()
			for i := range segments {
				dir := filepath.Join(r.dir, "luna:rgb:ring"+strconv.Itoa(i))
				for attr, want := range map[string]string{"trigger": "none", "brightness": brightness, "multi_intensity": "0 8 0"} {
					if got, err := os.ReadFile(filepath.Join(dir, attr)); err != nil || string(got) != want {
						t.Fatalf("ring%d/%s = %q, want %q, err %v", i, attr, got, want, err)
					}
				}
			}
		}
		r.Show(BlinkGreen, slog.Default())
		checkAll("50")
		time.Sleep(500 * time.Millisecond)
		checkAll("0")
		r.Show(BlinkGreen, slog.Default()) // Another observation must preserve the phase.
		checkAll("0")
		time.Sleep(500 * time.Millisecond)
		checkAll("50")
		time.Sleep(500 * time.Millisecond)
		checkAll("0")
		r.Show(SolidGreen, slog.Default())
		time.Sleep(time.Second)
		checkAll("50")

		r.Show(BlinkGreen, slog.Default())
		r.ShowPull(50, slog.Default())
		time.Sleep(time.Second)
		synctest.Wait()
		if r.applied != [segments]RingState{SolidGreen, SolidGreen, SolidGreen, BlinkGreen, RingOff, RingOff} {
			t.Fatalf("pull interrupted by a stale blink: %v", r.applied)
		}
	})
}

func TestRecoveryAndGestureRingPriority(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := testRing(t)
		defer r.Close()
		logger := slog.Default()
		check := func(state RingState, color string) {
			t.Helper()
			synctest.Wait()
			if r.applied != wholeRing(state) {
				t.Fatalf("ring = %v, want %v", r.applied, state)
			}
			for i := range segments {
				data, err := os.ReadFile(filepath.Join(r.dir, "luna:rgb:ring"+strconv.Itoa(i), "multi_intensity"))
				if err != nil || string(data) != color {
					t.Fatalf("ring%d = %q: %v", i, data, err)
				}
			}
		}
		r.Show(BlinkGreen, logger)
		r.RecoveryWaiting(time.Now().Add(2*time.Minute), logger)
		r.ShowPull(50, logger)
		check(SolidViolet, "6 0 8")
		r.Gesture(BlinkBlue, logger)
		check(SolidBlue, "0 0 8")
		time.Sleep(500 * time.Millisecond)
		check(RingOff, "0 0 8")
		r.Gesture(BlinkOrange, logger)
		check(SolidOrange, "8 3 0")
		time.Sleep(500 * time.Millisecond)
		check(RingOff, "8 3 0")
		r.Gesture(0, logger)
		check(SolidViolet, "6 0 8")
		time.Sleep(119 * time.Second)
		synctest.Wait()
		if r.applied != [segments]RingState{SolidGreen, SolidGreen, SolidGreen, BlinkGreen, RingOff, RingOff} {
			t.Fatal("progress after timeout", r.applied)
		}
		r.RecoveryWaiting(time.Now().Add(time.Minute), logger)
		r.RecoveryWaiting(time.Time{}, logger)
		r.Show(BlinkGreen, logger)
		r.RecoveryWaiting(time.Now().Add(2*time.Minute), logger)
		time.Sleep(time.Minute)
		check(SolidViolet, "6 0 8") // The previous request cannot clear this one.
		r.RecoveryWaiting(time.Time{}, logger)
		check(SolidGreen, "0 8 0")
		time.Sleep(500 * time.Millisecond)
		check(RingOff, "0 8 0")
	})
}

func TestFaultPatternsOnWholeRing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := testRing(t)
		defer r.Close()
		check := func(after time.Duration, want RingState) {
			t.Helper()
			time.Sleep(after)
			synctest.Wait()
			if r.applied != wholeRing(want) {
				t.Fatalf("frame %v, want %v", r.applied, want)
			}
		}
		r.Show(NetworkOffline, slog.Default())
		check(0, SolidOrange)
		check(200*time.Millisecond, RingOff)
		r.Show(NetworkOffline, slog.Default())
		check(200*time.Millisecond, SolidOrange)
		check(200*time.Millisecond, RingOff)
		check(time.Second, RingOff)
		check(400*time.Millisecond, SolidOrange)
		r.Show(RegistryUnavailable, slog.Default())
		check(0, SolidRed)
		check(500*time.Millisecond, SolidOrange)
		check(500*time.Millisecond, SolidRed)
		r.Show(SolidGreen, slog.Default())
		check(time.Second, SolidGreen)
	})
}

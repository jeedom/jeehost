package luna

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// Input reads the one physical gpio-keys device used by the native Luna image.
type Input struct {
	ready atomic.Bool
}

func (in *Input) Available() bool { return in.ready.Load() }

func openPowerKey() (*os.File, error) {
	devices, err := filepath.Glob("/sys/devices/platform/gpio-keys/input/input*/event*")
	if err != nil || len(devices) != 1 {
		return nil, fmt.Errorf("entrée GPIO du bouton Luna introuvable")
	}
	event := devices[0]
	f, err := os.OpenFile(filepath.Join("/dev/input", filepath.Base(event)), os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	// Check the opened node against the physical parent even if an event number
	// was reused between enumeration and open. USB and virtual inputs never match.
	info, statErr := f.Stat()
	dev, err := os.ReadFile(filepath.Join(event, "dev"))
	if statErr != nil || err != nil || info.Mode()&os.ModeCharDevice == 0 {
		f.Close()
		return nil, fmt.Errorf("entrée physique du bouton Luna indisponible")
	}
	id := info.Sys().(*syscall.Stat_t).Rdev
	if strings.TrimSpace(string(dev)) != fmt.Sprintf("%d:%d", unix.Major(id), unix.Minor(id)) {
		f.Close()
		return nil, fmt.Errorf("périphérique du bouton Luna indisponible")
	}
	// EVIOCSCLOCKID = _IOW('E', 0xa0, int) on amd64 and arm64.
	// An NTP correction during a hold must never turn a reboot into a shutdown.
	const evSetClockID = 0x400445a0
	if err := unix.IoctlSetPointerInt(int(f.Fd()), evSetClockID, unix.CLOCK_MONOTONIC); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

type PowerGestures struct {
	ShortPress func(pressed, released time.Time)
	Indicate   func(RingState)
	Power      func(action string)
}

// Start probes synchronously so the existing startup password policy sees the
// actual availability. Retry if the driver probes late or the input disappears.
func (in *Input) Start(ctx context.Context, gestures PowerGestures, logger *slog.Logger) <-chan struct{} {
	f, err := openPowerKey()
	in.ready.Store(err == nil)
	done := make(chan struct{})
	go func() {
		defer close(done)
		var lastError string
		for {
			if f != nil {
				lastError = ""
				file := f
				stop := context.AfterFunc(ctx, func() { file.Close() })
				var ts unix.Timespec
				now := time.Now()
				if err = unix.ClockGettime(unix.CLOCK_MONOTONIC, &ts); err == nil {
					// Translate evdev times into Go's monotonic time domain.
					err = readPowerKey(ctx, f, now.Add(-time.Duration(ts.Nano())), gestures)
				}
				in.ready.Store(false)
				stop()
				f.Close()
			}
			if ctx.Err() != nil {
				return
			}
			if err != nil && err.Error() != lastError {
				logger.Warn("Lecture du bouton Alimentation Luna indisponible", "error", err)
				lastError = err.Error()
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(5 * time.Second):
			}
			f, err = openPowerKey()
			in.ready.Store(err == nil)
		}
	}()
	return done
}

// struct input_event uses a 64-bit timeval on the supported amd64/arm64 hosts.
// The device uses CLOCK_MONOTONIC, including for events buffered before a read.
type inputEvent struct {
	Seconds, Micros int64
	Type, Code      uint16
	Value           int32
}

const (
	rebootHold   = 5 * time.Second
	poweroffHold = 10 * time.Second
	cancelHold   = 30 * time.Second
)

// Show the selection while the key is held. Joining on release or input loss
// prevents a late timer from painting over the next gesture.
func indicateHold(pressed time.Time, indicate func(RingState)) func() {
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		var indicated bool
		defer func() {
			if indicated {
				indicate(0)
			}
		}()
		for _, threshold := range []struct {
			at    time.Duration
			state RingState
		}{
			{rebootHold, BlinkBlue}, {poweroffHold, BlinkOrange}, {cancelHold, 0},
		} {
			timer := time.NewTimer(time.Until(pressed.Add(threshold.at)))
			select {
			case <-stop:
				timer.Stop()
				return
			case <-timer.C:
				indicate(threshold.state)
				indicated = threshold.state != 0
			}
		}
	}()
	return func() { close(stop); <-done }
}

func readPowerKey(ctx context.Context, r io.Reader, origin time.Time, gestures PowerGestures) error {
	var pressed time.Time
	var stopHints func()
	clear := func() {
		if stopHints != nil {
			stopHints()
			stopHints = nil
		}
		pressed = time.Time{}
	}
	defer clear()
	var dropped bool
	var event inputEvent
	for {
		if err := binary.Read(r, binary.NativeEndian, &event); err != nil {
			return err
		}
		if event.Type == unix.EV_SYN {
			switch event.Code {
			case 3: // SYN_DROPPED: discard the incomplete gesture.
				clear()
				dropped = true
			case 0: // SYN_REPORT: await a fresh press.
				dropped = false
			}
			continue
		}
		// Factory eventd maps KEY_RIGHTALT (100) on gpio-keys to battery_power_switch.
		if dropped || event.Type != unix.EV_KEY || event.Code != 100 {
			continue
		}
		when := origin.Add(time.Duration(event.Seconds)*time.Second + time.Duration(event.Micros)*time.Microsecond)
		age := time.Since(when)
		switch event.Value {
		case 1:
			if pressed.IsZero() && ctx.Err() == nil && age >= 0 && age < time.Second {
				pressed = when
				stopHints = indicateHold(pressed, gestures.Indicate)
			}
		case 0:
			start := pressed
			clear()
			if start.IsZero() || age < 0 || age >= time.Second || ctx.Err() != nil {
				continue
			}
			held := when.Sub(start)
			switch {
			case held <= 0 || held >= cancelHold:
				continue
			case held < time.Second:
				// Refresh the wall-clock portion for the browser's grant expiry.
				released := time.Now()
				released = released.Add(-released.Sub(when))
				gestures.ShortPress(released.Add(-held), released)
			case held >= poweroffHold:
				gestures.Power("poweroff")
			case held >= rebootHold:
				gestures.Power("reboot")
			}
		}
	}
}

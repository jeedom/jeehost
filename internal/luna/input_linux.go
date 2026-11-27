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
	return f, nil
}

// Start probes synchronously so the existing startup password policy sees the
// actual availability. Retry if the driver probes late or the input disappears.
func (in *Input) Start(ctx context.Context, approve func(time.Time, time.Time), logger *slog.Logger) {
	f, err := openPowerKey()
	in.ready.Store(err == nil)
	go func() {
		var lastError string
		for {
			if f != nil {
				lastError = ""
				file := f
				stop := context.AfterFunc(ctx, func() { file.Close() })
				err = readPowerKey(f, approve)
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
}

// struct input_event uses a 64-bit timeval on the supported amd64/arm64 hosts.
// evdev timestamps default to CLOCK_REALTIME and survive delayed reads.
type inputEvent struct {
	Seconds, Micros int64
	Type, Code      uint16
	Value           int32
}

func readPowerKey(r io.Reader, approve func(time.Time, time.Time)) error {
	var pressed time.Time
	var dropped bool
	var event inputEvent
	for {
		if err := binary.Read(r, binary.NativeEndian, &event); err != nil {
			return err
		}
		if event.Type == unix.EV_SYN {
			switch event.Code {
			case 3: // SYN_DROPPED: discard the incomplete gesture.
				pressed, dropped = time.Time{}, true
			case 0: // SYN_REPORT: await a fresh press.
				dropped = false
			}
			continue
		}
		// Factory eventd maps KEY_RIGHTALT (100) on gpio-keys to battery_power_switch.
		if dropped || event.Type != unix.EV_KEY || event.Code != 100 {
			continue
		}
		when := time.Unix(event.Seconds, event.Micros*1000)
		switch event.Value {
		case 1:
			if pressed.IsZero() {
				pressed = when
			}
		case 0:
			if !pressed.IsZero() {
				approve(pressed, when)
				pressed = time.Time{}
			}
		}
	}
}

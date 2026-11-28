package luna

import (
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"
)

const segments = 6

type RingState uint8

const (
	BlinkGreen RingState = iota + 1
	SolidGreen
	SolidRed
	RingOff
	SolidBlue
	SolidViolet
	SolidOrange
	BlinkBlue
	BlinkOrange
	SolidYellow
	BlinkYellow
	JeegoStarting
)

// base is the latest supervision frame, even while a button gesture or a
// password recovery temporarily owns the display.
type Ring struct {
	dir           string
	mu            sync.Mutex
	base          [segments]RingState
	gesture       RingState
	recoveryUntil time.Time
	expiry        *time.Timer
	blinking      RingState
	applied       [segments]RingState
	lastError     string
	stopBlink     func()
}

func DetectRing() *Ring {
	if DefaultButton().NativeBoard() {
		return &Ring{dir: "/sys/class/leds"}
	}
	return nil
}

func (r *Ring) Show(state RingState, logger *slog.Logger) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if state == JeegoStarting {
		r.base = progressFrame(2, SolidYellow, BlinkYellow)
	} else {
		r.base = wholeRing(state)
	}
	r.render(logger)
}

// Gesture shows the action selected by the current physical hold, or clears it with zero.
func (r *Ring) Gesture(state RingState, logger *slog.Logger) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.gesture = state
	r.render(logger)
}

// RecoveryWaiting clears at the deadline even if the browser disappears.
func (r *Ring) RecoveryWaiting(until time.Time, logger *slog.Logger) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.expiry != nil {
		r.expiry.Stop()
		r.expiry = nil
	}
	r.recoveryUntil = until
	if !until.IsZero() {
		r.expiry = time.AfterFunc(time.Until(until), func() {
			r.mu.Lock()
			defer r.mu.Unlock()
			if r.recoveryUntil == until {
				r.recoveryUntil = time.Time{}
				r.expiry = nil
				r.render(logger)
			}
		})
	}
	r.render(logger)
}

func wholeRing(state RingState) (frame [segments]RingState) {
	for i := range frame {
		frame[i] = state
	}
	return frame
}

// All callers hold mu. A blinking worker owns the output until it is joined.
func (r *Ring) render(logger *slog.Logger) {
	frame := r.base
	if r.gesture != 0 {
		frame = wholeRing(r.gesture)
	} else if !r.recoveryUntil.IsZero() {
		frame = wholeRing(SolidViolet)
	}
	var color RingState
	if frame == wholeRing(frame[0]) {
		switch frame[0] {
		case BlinkGreen:
			color = SolidGreen
		case BlinkBlue:
			color = SolidBlue
		case BlinkOrange:
			color = SolidOrange
		}
	}
	if color != 0 && r.blinking == color {
		return
	}
	r.stopWorker()
	if color == 0 {
		r.show(frame, logger)
		return
	}
	r.blinking = color
	r.show(wholeRing(color), logger)
	stop, done := make(chan struct{}), make(chan struct{})
	r.stopBlink = func() {
		close(stop)
		<-done
	}
	go func() {
		defer close(done)
		ticker := time.NewTicker(500 * time.Millisecond)
		defer ticker.Stop()
		next := RingOff
		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
				r.show(wholeRing(next), logger)
				if next == RingOff {
					next = color
				} else {
					next = RingOff
				}
			}
		}
	}()
}

func (r *Ring) stopWorker() {
	if r.stopBlink != nil {
		r.stopBlink()
		r.stopBlink = nil
		r.blinking = 0
	}
}

func (r *Ring) Close() {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.expiry != nil {
		r.expiry.Stop()
		r.expiry = nil
	}
	if r.gesture != 0 || !r.recoveryUntil.IsZero() {
		r.gesture = 0
		r.recoveryUntil = time.Time{}
		r.render(slog.Default())
	}
	r.stopWorker()
}

// The last segment keeps blinking until the pull ends; all solid green is
// reserved for a healthy Jeedom, including when Docker reports all layers done.
func (r *Ring) ShowPull(percent int, logger *slog.Logger) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	current := max(0, min(99, percent)) * segments / 100
	r.base = progressFrame(current, SolidGreen, BlinkGreen)
	r.render(logger)
}

func progressFrame(current int, solid, blink RingState) (frame [segments]RingState) {
	for i := range frame {
		switch {
		case i < current:
			frame[i] = solid
		case i == current:
			frame[i] = blink
		default:
			frame[i] = RingOff
		}
	}
	return frame
}

func (r *Ring) show(frame [segments]RingState, logger *slog.Logger) {
	if r == nil || r.applied == frame {
		return
	}
	for i, state := range frame {
		if r.applied[i] == state {
			continue
		}
		dir := filepath.Join(r.dir, "luna:rgb:ring"+strconv.Itoa(i))
		if err := setSegment(dir, state); err != nil {
			r.applied[i] = 0
			if !errors.Is(err, os.ErrNotExist) && err.Error() != r.lastError {
				logger.Warn("Anneau Luna indisponible", "error", err)
				r.lastError = err.Error()
			}
			return
		}
		r.applied[i] = state
	}
	r.lastError = ""
}

func setSegment(dir string, state RingState) error {
	write := func(attr, value string) error {
		return os.WriteFile(filepath.Join(dir, attr), []byte(value), 0)
	}
	if state == RingOff {
		// The LED class also detaches the timer on a zero brightness write.
		return write("brightness", "0")
	}
	color := "0 8 0"
	switch state {
	case SolidBlue:
		color = "0 0 8"
	case SolidYellow, BlinkYellow:
		color = "12 5 0"
	case SolidOrange:
		color = "8 3 0"
	case SolidViolet:
		color = "6 0 8"
	case SolidRed:
		color = "8 0 0"
	}
	if err := write("multi_intensity", color); err != nil {
		return err
	}
	if state == BlinkGreen || state == BlinkYellow {
		return write("trigger", "timer")
	}
	if err := write("trigger", "none"); err != nil {
		return err
	}
	max, err := os.ReadFile(filepath.Join(dir, "max_brightness"))
	if err != nil {
		return err
	}
	return write("brightness", string(max))
}

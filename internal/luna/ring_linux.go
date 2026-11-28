package luna

import (
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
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
)

// The observation loop owns the ring. While blinking, one worker owns the
// output between observations and is joined before any other display starts.
type Ring struct {
	dir       string
	applied   [segments]RingState
	lastError string
	stopBlink func()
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
	if state == BlinkGreen && r.stopBlink != nil {
		return
	}
	r.StopBlink()
	if state != BlinkGreen {
		r.showAll(state, logger)
		return
	}

	// Start in a known phase, including the segment that blinked on its
	// own during the Docker pull. All subsequent edges share one clock.
	r.showAll(SolidGreen, logger)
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
				r.showAll(next, logger)
				if next == RingOff {
					next = SolidGreen
				} else {
					next = RingOff
				}
			}
		}
	}()
}

func (r *Ring) StopBlink() {
	if r != nil && r.stopBlink != nil {
		r.stopBlink()
		r.stopBlink = nil
	}
}

func (r *Ring) showAll(state RingState, logger *slog.Logger) {
	var frame [segments]RingState
	for i := range frame {
		frame[i] = state
	}
	r.show(frame, logger)
}

// The last segment keeps blinking until the pull ends; all solid green is
// reserved for a healthy Jeedom, including when Docker reports all layers done.
func (r *Ring) ShowPull(percent int, logger *slog.Logger) {
	r.StopBlink()
	current := max(0, min(99, percent)) * segments / 100
	var frame [segments]RingState
	for i := range frame {
		switch {
		case i < current:
			frame[i] = SolidGreen
		case i == current:
			frame[i] = BlinkGreen
		default:
			frame[i] = RingOff
		}
	}
	r.show(frame, logger)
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
	case SolidRed:
		color = "8 0 0"
	}
	if err := write("multi_intensity", color); err != nil {
		return err
	}
	if state == BlinkGreen {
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

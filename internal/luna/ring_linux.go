package luna

import (
	"bytes"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
)

type RingState uint8

const (
	BlinkGreen RingState = iota + 1
	SolidGreen
	SolidRed
	RingOff
)

// Ring is driven only by the service observation loop.
type Ring struct {
	dir       string
	applied   RingState
	lastError string
}

func DetectRing() *Ring {
	compatible, _ := os.ReadFile("/sys/firmware/devicetree/base/compatible")
	for _, id := range bytes.Split(compatible, []byte{0}) {
		if string(id) == "jeedom,luna" {
			return &Ring{dir: "/sys/class/leds"}
		}
	}
	return nil
}

func (r *Ring) Show(state RingState, logger *slog.Logger) {
	if r == nil || state == r.applied {
		return
	}
	// A partial update must be repaired even if the next observation returns
	// to the previous state. A late driver probe is retried on the next cycle.
	r.applied = 0
	for i := 0; i < 6; i++ {
		dir := filepath.Join(r.dir, "luna:rgb:ring"+strconv.Itoa(i))
		if err := setSegment(dir, state); err != nil {
			if !errors.Is(err, os.ErrNotExist) && err.Error() != r.lastError {
				logger.Warn("Anneau Luna indisponible", "error", err)
				r.lastError = err.Error()
			}
			return
		}
	}
	r.applied = state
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
	if state == SolidRed {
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

package luna

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"testing"
	"time"
)

func TestReadOnlyCompletePowerGestures(t *testing.T) {
	events := []inputEvent{
		{1, 0, 1, 100, 0},                    // release at startup
		{1, 1, 1, 116, 1}, {1, 2, 1, 116, 0}, // other key
		{1, 3, 1, 100, 1}, {1, 4, 0, 3, 0}, // dropped while held
		{1, 5, 1, 100, 1}, {1, 6, 0, 0, 0}, {1, 7, 1, 100, 0},
		{2, 100, 1, 100, 1}, {2, 111, 1, 100, 2}, {2, 200100, 1, 100, 0},
		{3, 0, 1, 100, 1}, // unplug while held
	}
	var data bytes.Buffer
	if err := binary.Write(&data, binary.NativeEndian, events); err != nil {
		t.Fatal(err)
	}
	var count int
	err := readPowerKey(&data, func(press, release time.Time) {
		count++
		if !press.Equal(time.Unix(2, 100000)) || release.Sub(press) != 200*time.Millisecond {
			t.Fatal(press, release)
		}
	})
	if !errors.Is(err, io.EOF) || count != 1 {
		t.Fatalf("gestures %d, err %v", count, err)
	}
}

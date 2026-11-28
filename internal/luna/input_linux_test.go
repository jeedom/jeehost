package luna

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"slices"
	"testing"
	"testing/synctest"
	"time"
)

func TestReadOnlyCompletePowerGestures(t *testing.T) {
	events := []inputEvent{
		{2, 0, 1, 100, 0},                    // release at startup
		{2, 1, 1, 116, 1}, {2, 2, 1, 116, 0}, // other key
		{2, 3, 1, 100, 1}, {2, 4, 0, 3, 0}, // dropped while held
		{2, 5, 1, 100, 1}, {2, 6, 0, 0, 0}, {2, 7, 1, 100, 0},
		{2, 100, 1, 100, 1}, {2, 111, 1, 100, 2}, {2, 200100, 1, 100, 0},
		{2, 200101, 1, 100, 1}, // unplug while held
	}
	var data bytes.Buffer
	if err := binary.Write(&data, binary.NativeEndian, events); err != nil {
		t.Fatal(err)
	}
	var count int
	origin := time.Now().Add(-2201 * time.Millisecond)
	err := readPowerKey(t.Context(), &data, origin, PowerGestures{Indicate: func(RingState) {}, Power: func(action string) { t.Fatal(action) }, ShortPress: func(press, release time.Time) {
		count++
		if !press.Equal(origin.Add(2*time.Second+100*time.Microsecond)) || release.Sub(press) != 200*time.Millisecond {
			t.Fatal(press, release)
		}
	}})
	if !errors.Is(err, io.EOF) || count != 1 {
		t.Fatalf("gestures %d, err %v", count, err)
	}
}

func TestPowerHoldSelectionAndRelease(t *testing.T) {
	const us = time.Microsecond
	for _, tc := range []struct {
		hold  time.Duration
		want  string
		hints []RingState
	}{
		{time.Second - us, "short", nil}, {time.Second, "", nil}, {rebootHold - us, "", nil},
		{rebootHold, "reboot", []RingState{BlinkBlue}}, {poweroffHold - us, "reboot", []RingState{BlinkBlue}},
		{poweroffHold, "poweroff", []RingState{BlinkBlue, BlinkOrange}},
		{cancelHold - us, "poweroff", []RingState{BlinkBlue, BlinkOrange}},
		{cancelHold, "", []RingState{BlinkBlue, BlinkOrange, 0}},
		{time.Minute, "", []RingState{BlinkBlue, BlinkOrange, 0}},
	} {
		t.Run(tc.hold.String(), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				origin := time.Now()
				rd, wr := io.Pipe()
				var hints []RingState
				var actions []string
				go readPowerKey(t.Context(), rd, origin, PowerGestures{
					ShortPress: func(p, r time.Time) {
						if r.Sub(p) != tc.hold {
							t.Errorf("duration %v", r.Sub(p))
						}
						actions = append(actions, "short")
					},
					Power:    func(action string) { actions = append(actions, action) },
					Indicate: func(state RingState) { hints = append(hints, state) },
				})
				send := func(v int32) {
					d := time.Since(origin)
					if err := binary.Write(wr, binary.NativeEndian, inputEvent{int64(d / time.Second), int64(d % time.Second / us), 1, 100, v}); err != nil {
						t.Fatal(err)
					}
					synctest.Wait()
				}
				send(1)
				time.Sleep(tc.hold)
				synctest.Wait()
				if len(actions) != 0 || !slices.Equal(hints, tc.hints) {
					t.Fatalf("while held: actions %v, indications %v", actions, hints)
				}
				send(0)
				send(0)
				wr.Close()
				synctest.Wait()
				if (tc.want == "" && len(actions) != 0) || (tc.want != "" && !slices.Equal(actions, []string{tc.want})) {
					t.Fatal(actions)
				}
				if len(hints) > 0 && hints[len(hints)-1] != 0 {
					t.Fatal("active indication after release", hints)
				}
			})
		})
	}
}

func TestInterruptedPowerHold(t *testing.T) {
	for _, reason := range []string{"drop", "disconnect", "cancel", "stale release"} {
		t.Run(reason, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				origin := time.Now()
				rd, wr := io.Pipe()
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				var hint RingState
				fail := func(action string) { t.Errorf("unexpected %s", action) }
				go readPowerKey(ctx, rd, origin, PowerGestures{Power: fail, ShortPress: func(time.Time, time.Time) { fail("approval") }, Indicate: func(s RingState) { hint = s }})
				send := func(e inputEvent) {
					if err := binary.Write(wr, binary.NativeEndian, e); err != nil {
						t.Fatal(err)
					}
					synctest.Wait()
				}
				send(inputEvent{0, 0, 1, 100, 1})
				time.Sleep(7 * time.Second)
				synctest.Wait()
				if hint != BlinkBlue {
					t.Fatal(hint)
				}
				switch reason {
				case "drop":
					send(inputEvent{7, 0, 0, 3, 0})
					send(inputEvent{7, 0, 0, 0, 0})
					send(inputEvent{7, 0, 1, 100, 0})
				case "cancel":
					cancel()
					send(inputEvent{7, 0, 1, 100, 0})
				case "stale release":
					send(inputEvent{5, 0, 1, 100, 0})
				}
				wr.Close()
				time.Sleep(time.Minute)
				synctest.Wait()
				if hint != 0 {
					t.Fatal("active hint after loss", hint)
				}
			})
		})
	}
}

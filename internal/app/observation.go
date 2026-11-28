package app

import (
	"sync"
	"time"

	"github.com/jeedom/jeego/internal/deploy"
	"github.com/jeedom/jeego/internal/luna"
)

func lunaRingState(report deploy.Report) luna.RingState {
	switch {
	case report.State != nil && report.State.Desired == "stopped":
		return luna.RingOff
	case report.InstanceStatus == "healthy":
		return luna.SolidGreen
	case report.State != nil && report.State.Recovery.Suspended:
		return luna.SolidRed
	case report.State == nil || (report.State.Phase == "planned" && report.State.ImageID == ""):
		return luna.JeegoStarting
	default:
		return luna.BlinkGreen
	}
}

const (
	viewerLifetime  = 30 * time.Second
	idleObservation = 5 * time.Minute
)

// Browser status polling renews one bounded lease shared by all viewers. Hidden
// or closed pages stop polling, so they need no reliable unload notification.
type viewers struct {
	mu       sync.Mutex
	lastSeen time.Time
	now      func() time.Time
	wake     chan struct{}
	wakeDisk chan struct{}
}

func newViewers() *viewers {
	return &viewers{now: time.Now, wake: make(chan struct{}, 1), wakeDisk: make(chan struct{}, 1)}
}

func (v *viewers) visit() {
	v.mu.Lock()
	defer v.mu.Unlock()
	now := v.now()
	wasActive := !v.lastSeen.IsZero() && now.Sub(v.lastSeen) < viewerLifetime
	v.lastSeen = now
	if !wasActive {
		for _, wake := range []chan struct{}{v.wake, v.wakeDisk} {
			select {
			case wake <- struct{}{}:
			default:
			}
		}
	}
}

func (v *viewers) active() bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return !v.lastSeen.IsZero() && v.now().Sub(v.lastSeen) < viewerLifetime
}

func (v *viewers) diskInterval() time.Duration {
	if v.active() {
		return time.Minute
	}
	return idleObservation
}

type observationPlan struct {
	supervision, networkRecovery, metrics, network bool
}

// Only the observation goroutine owns this schedule. Safety work has its own
// deadlines, independent of browser activity and the slower telemetry cadence.
type observationSchedule struct {
	lastSupervision, lastRecovery, lastMetrics, lastNetwork time.Time
	wasActive                                               bool
}

func (s *observationSchedule) next(now time.Time, active, safetyCycle bool) observationPlan {
	waking := active && !s.wasActive
	s.wasActive = active
	networkInterval := idleObservation
	if active {
		networkInterval = 15 * time.Second
	}
	due := func(last *time.Time, interval time.Duration, force bool) bool {
		if force || last.IsZero() || now.Sub(*last) >= interval {
			*last = now
			return true
		}
		return false
	}
	return observationPlan{
		supervision:     safetyCycle && due(&s.lastSupervision, deploy.ObservationInterval, false),
		networkRecovery: safetyCycle && due(&s.lastRecovery, 15*time.Second, false),
		metrics:         due(&s.lastMetrics, idleObservation, waking || active && safetyCycle),
		network:         due(&s.lastNetwork, networkInterval, waking),
	}
}

package app

import (
	"context"
	"sync"
	"time"

	"github.com/jeedom/jeehost/internal/deploy"
	"github.com/jeedom/jeehost/internal/luna"
	"github.com/jeedom/jeehost/internal/provision"
	"github.com/jeedom/jeehost/internal/tasks"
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
		return luna.JeehostStarting
	default:
		return luna.BlinkGreen
	}
}

// Remember the last observed pull when a cable is unplugged. Reconnecting
// alone, or seeing the same counter, does not mean any new bytes arrived.
type lunaDownloadWait struct {
	waiting       bool
	taskID        string
	failedOffline string
	percent       int
}

// A zero display requests the normal per-segment progress frame.
func (w *lunaDownloadWait) display(base luna.RingState, offline bool, install tasks.ImageInstallStatus) luna.RingState {
	if offline {
		w.waiting = base == luna.JeehostStarting
		w.taskID, w.percent = install.TaskID, install.Percent
		w.failedOffline = install.FailedTaskID
		return luna.NetworkOffline
	}
	// A retry inherits the previous failure until the first bytes arrive.
	// Ignore both a finished failure and an in-flight attempt seen offline.
	freshFailure := install.FailedTaskID != "" && install.FailedTaskID != w.failedOffline && install.FailedTaskID != w.taskID
	if base != luna.JeehostStarting || (freshFailure && install.OtherFailure) {
		w.waiting = false
		return base
	}
	if freshFailure && install.RegistryUnavailable {
		return luna.RegistryUnavailable
	}
	if w.waiting && (!install.Pulling || install.Percent == 0 || (install.TaskID == w.taskID && install.Percent <= w.percent)) {
		return luna.NetworkOffline
	}
	w.waiting = false
	if install.Pulling {
		if install.TaskID == w.taskID {
			w.taskID = "" // This same attempt resumed and can now report a new failure.
		}
		return 0
	}
	return base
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

// Keep potentially slow checks outside the service watchdog and HTTP handlers.
func monitorUpdates(ctx context.Context, m provision.Maintainer, publish func([]string, bool, provision.UnattendedStatus)) {
	ticker := time.NewTicker(5 * time.Minute)
	defer ticker.Stop()
	var alerts []string
	var nextCheck time.Time
	var restart bool
	for {
		health, errHealth := m.UnattendedHealth(ctx)
		if errHealth == nil {
			alerts = nil
			if health.ListsOverdue {
				alerts = append(alerts, "Aucune actualisation réussie des dépôts Debian depuis au moins 3 jours.")
			}
			if health.RunOverdue {
				delay := map[string]string{"daily": "3 jours", "weekly": "3 semaines", "monthly": "3 mois"}[health.Frequency]
				alerts = append(alerts, "Aucune vérification automatique réussie des mises à jour de sécurité depuis au moins "+delay+".")
			}
			publish(alerts, restart, health)
		}
		if health.RestartCheckAvailable && time.Now().After(nextCheck) {
			nextCheck = time.Now().Add(time.Hour)
			if pending, err := m.PendingRestart(ctx); err == nil {
				restart = pending
				if errHealth == nil {
					publish(alerts, restart, health)
				}
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

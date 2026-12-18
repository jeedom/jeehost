package deploy

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jeedom/jeehost/internal/lock"
)

type ServiceOperation struct {
	Action string `json:"action"`
	TaskID string `json:"task_id"`
}

type serviceObservation struct {
	mu        sync.RWMutex
	operation atomic.Pointer[ServiceOperation]
	last      atomic.Pointer[serviceSample]
}

type serviceSample struct {
	status string
	at     time.Time
}

// The HTTP APIs and automatic updates share the same slots, including
// shallow copies of Manager made to pin automatic image updates.
func (m *Manager) observation(id string) *serviceObservation {
	slot, _ := m.observations.LoadOrStore(id, &serviceObservation{})
	return slot.(*serviceObservation)
}

// Writes are still serialized by tasks. A reader never waits for a pull or
// sees a half-replaced group. An unrelated operation only disables writes.
func (m *Manager) serviceStatus(ctx context.Context, shared Engine, d ServiceManifest) ServiceStatus {
	slot := m.observation(d.ID)
	if !slot.mu.TryRLock() {
		r := ServiceStatus{ID: d.ID, Name: d.Name, Status: "busy", ObservationBusy: true, MutationBusy: true, Operation: slot.operation.Load()}
		if last := slot.last.Load(); last != nil {
			r.LastStatus = last.status
			r.ObservedAt = &last.at
		}
		return r
	}
	defer slot.mu.RUnlock()
	r := m.readServiceStatus(ctx, shared, d)
	sample := &serviceSample{status: r.Status, at: m.Now()}
	slot.last.Store(sample)
	r.ObservedAt = &sample.at
	// This check is advisory only. Mutations always revalidate under the
	// exclusive operation lock, even if it was free at observation time.
	if l, err := lock.AcquireRead(m.Tasks.LockPath); err == nil {
		l.Close()
	} else {
		r.MutationBusy = true
		if !errors.Is(err, lock.ErrBusy) {
			r.Error = err.Error()
		}
	}
	return r
}

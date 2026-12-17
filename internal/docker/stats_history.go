package docker

import (
	"sync"
	"time"
)

// Keep a baseline across five-minute idle observations, with scheduling margin.
const statsLifetime = 6 * time.Minute
const maxStatsSamples = 512

// StatsHistory keeps only CPU counters, shared by short-lived clients for the
// same daemon. It never caches a resource response or hides a failed request.
// The zero value is ready for concurrent use. Entries expire and memory is bounded.
type StatsHistory struct {
	mu        sync.Mutex
	samples   map[string]cpuSample
	nextPrune time.Time
}

type cpuSample struct {
	total, system uint64
	read, seen    time.Time
}

func (h *StatsHistory) resources(id string, s containerStats, now time.Time) Resources {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.samples == nil {
		h.samples = make(map[string]cpuSample)
	}
	if !now.Before(h.nextPrune) {
		for key, sample := range h.samples {
			if now.Sub(sample.seen) > statsLifetime {
				delete(h.samples, key)
			}
		}
		h.nextPrune = now.Add(time.Minute)
	}
	// One-shot responses need two successive Jeehost observations for CPU usage.
	// Missing, expired, reset or out-of-order counters must not look like zero.
	s.PreviousCPU = cpuStats{}
	if s.Read.IsZero() || s.CPU.System == 0 {
		delete(h.samples, id)
		return s.resources()
	}
	previous, exists := h.samples[id]
	if exists && !s.Read.After(previous.read) && now.Sub(previous.seen) <= statsLifetime {
		return s.resources()
	}
	if exists && now.Sub(previous.seen) <= statsLifetime {
		s.PreviousCPU.System = previous.system
		s.PreviousCPU.Usage.Total = previous.total
	}
	if !exists && len(h.samples) >= maxStatsSamples {
		var oldest string
		var seen time.Time
		for key, sample := range h.samples {
			if seen.IsZero() || sample.seen.Before(seen) {
				oldest, seen = key, sample.seen
			}
		}
		delete(h.samples, oldest)
	}
	h.samples[id] = cpuSample{total: s.CPU.Usage.Total, system: s.CPU.System, read: s.Read, seen: now}
	return s.resources()
}

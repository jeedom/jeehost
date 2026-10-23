package docker

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"testing"
	"time"
)

func sampleStats() containerStats {
	var s containerStats
	s.CPU.Usage.Total, s.PreviousCPU.Usage.Total = 150, 100
	s.CPU.System, s.PreviousCPU.System = 1100, 1000
	s.CPU.Online = 4
	memory := uint64(1024 << 20)
	s.Memory.Usage = &memory
	s.Memory.Limit = 2 << 30
	s.Memory.Stats = map[string]uint64{"inactive_file": 128 << 20}
	return s
}

func TestCPUNormalizedToTotalHostCapacity(t *testing.T) {
	for _, tc := range []struct {
		name          string
		cores         uint32
		usage, system uint64
		want          float64
	}{
		{"single-core-busy", 1, 100, 100, 100},
		{"one-of-four-cores-busy", 4, 100, 400, 25},
		{"all-four-cores-busy", 4, 400, 400, 100},
		{"two-of-eight-cores-busy", 8, 200, 800, 25},
		{"unknown-core-count", 0, 100, 400, 25},
		{"idle", 4, 0, 400, 0},
		{"sampling-overrun", 4, 401, 400, 100},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := sampleStats()
			s.CPU.Online = tc.cores
			s.CPU.Usage.Total = s.PreviousCPU.Usage.Total + tc.usage
			s.CPU.System = s.PreviousCPU.System + tc.system
			r := s.resources()
			if r.CPUPercent == nil || *r.CPUPercent != tc.want {
				t.Fatal(r)
			}
		})
	}
}

func TestResourcesAccountForMultipleCPUsAndCgroupCache(t *testing.T) {
	for _, version := range []string{"v1", "v2"} {
		t.Run(version, func(t *testing.T) {
			s := sampleStats()
			if version == "v1" {
				s.Memory.Stats = map[string]uint64{"total_inactive_file": 128 << 20, "inactive_file": 64 << 20}
			}
			r := s.resources()
			if r.CPUPercent == nil || *r.CPUPercent != 50 || r.CPUCount != 4 {
				t.Fatal(r)
			}
			if r.MemoryBytes == nil || *r.MemoryBytes != 896<<20 || r.MemoryPercent == nil || *r.MemoryPercent != 43.75 {
				t.Fatal(r)
			}
		})
	}
}

func TestCPUSamplingNeverTreatsMissingOrResetCountersAsZeroUsage(t *testing.T) {
	for _, scenario := range []string{"missing-previous", "system-reset", "cpu-reset", "same-system", "missing-cpus", "per-cpu-fallback", "idle"} {
		t.Run(scenario, func(t *testing.T) {
			s := sampleStats()
			switch scenario {
			case "missing-previous":
				s.PreviousCPU.System = 0
			case "system-reset":
				s.CPU.System = 900
			case "cpu-reset":
				s.CPU.Usage.Total = 50
			case "same-system":
				s.CPU.System = s.PreviousCPU.System
			case "missing-cpus":
				s.CPU.Online = 0
			case "per-cpu-fallback":
				s.CPU.Online = 0
				s.CPU.Usage.PerCPU = []uint64{1, 2}
			case "idle":
				s.CPU.Usage.Total = s.PreviousCPU.Usage.Total
			}
			r := s.resources()
			switch scenario {
			case "per-cpu-fallback", "missing-cpus":
				if r.CPUPercent == nil || *r.CPUPercent != 50 {
					t.Fatal(r)
				}
			case "idle":
				if r.CPUPercent == nil || *r.CPUPercent != 0 {
					t.Fatal(r)
				}
			default:
				if r.CPUPercent != nil {
					t.Fatal("invalid counters displayed as a measurement", r)
				}
			}
		})
	}
}

func TestMemorySamplingHandlesAbsentLimitCacheAndUnsupportedAccounting(t *testing.T) {
	s := sampleStats()
	s.Memory.Stats["inactive_file"] = 2 << 30
	s.Memory.Limit = 0
	r := s.resources()
	if r.MemoryBytes == nil || *r.MemoryBytes != 1024<<20 || r.MemoryPercent != nil {
		t.Fatal(r)
	}
	s.Memory.Usage = nil
	if r = s.resources(); r.MemoryBytes != nil || r.MemoryPercent != nil {
		t.Fatal(r)
	}
	zero := uint64(0)
	s.Memory.Usage = &zero
	if r = s.resources(); r.MemoryBytes == nil || *r.MemoryBytes != 0 {
		t.Fatal(r)
	}
}

func TestStatsUsesOneBoundedNonStreamingRequest(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.RequestURI() != "/v1.41/containers/owned-id/stats?stream=false&one-shot=true" {
			t.Error(r.Method, r.URL)
		}
		s := sampleStats()
		s.Read = time.Date(2026, 10, 22, 12, 0, 0, 0, time.UTC)
		json.NewEncoder(w).Encode(s)
	})
	c.API = "/v1.41"
	r, err := c.Stats(context.Background(), "owned-id")
	if err != nil || r.CPUPercent == nil || *r.CPUPercent != 50 || r.SampledAt.IsZero() {
		t.Fatal(r, err)
	}
}

func TestOneShotStatsShareCountersAcrossClientsWithoutCachingResponses(t *testing.T) {
	s := sampleStats()
	s.Read = time.Now().UTC()
	status := http.StatusOK
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("one-shot") != "true" || r.URL.Query().Get("stream") != "false" {
			t.Error("blocking stats requested", r.URL)
		}
		w.WriteHeader(status)
		json.NewEncoder(w).Encode(s)
	})
	c.StatsHistory = &StatsHistory{}
	r, err := c.Stats(context.Background(), "owned-id")
	if err != nil || r.CPUPercent != nil || r.MemoryBytes == nil {
		t.Fatal("first sample must expose memory without inventing CPU", r, err)
	}
	// Observation closes its client and creates a new one on the next cycle.
	c.Close()
	next := &Client{HTTP: c.HTTP, Base: c.Base, StatsHistory: c.StatsHistory}
	s.Read = s.Read.Add(time.Second)
	s.CPU.Usage.Total += 50
	s.CPU.System += 100
	r, err = next.Stats(context.Background(), "owned-id")
	if err != nil || r.CPUPercent == nil || *r.CPUPercent != 50 {
		t.Fatal("lost CPU history between clients", r, err)
	}
	if r, err = next.Stats(context.Background(), "replacement-id"); err != nil || r.CPUPercent != nil {
		t.Fatal("replacement reused the old container's counters", r, err)
	}
	status = http.StatusInternalServerError
	if r, err = next.Stats(context.Background(), "owned-id"); err == nil || r.MemoryBytes != nil || r.CPUPercent != nil {
		t.Fatal("cached metrics hid an engine failure", r, err)
	}
}

func TestStatsHistoryRejectsResetStaleAndOutOfOrderCounters(t *testing.T) {
	for _, scenario := range []string{"valid", "minute-interval", "idle-interval", "idle-delayed", "expired", "cpu-reset", "system-reset", "same-read", "older-read", "missing-read", "missing-system"} {
		t.Run(scenario, func(t *testing.T) {
			var history StatsHistory
			now := time.Now()
			s := sampleStats()
			s.Read = now
			history.resources("id", s, now)
			s.Read = now.Add(time.Second)
			s.CPU.Usage.Total += 50
			s.CPU.System += 100
			received := now.Add(time.Second)
			switch scenario {
			case "minute-interval":
				received = now.Add(time.Minute)
				s.Read = received
			case "idle-interval", "idle-delayed":
				received = now.Add(5 * time.Minute)
				if scenario == "idle-delayed" {
					received = received.Add(15 * time.Second)
				}
				s.Read = received
			case "expired":
				received = now.Add(statsLifetime + time.Second)
			case "cpu-reset":
				s.CPU.Usage.Total = 1
			case "system-reset":
				s.CPU.System = 1
			case "same-read":
				s.Read = now
			case "older-read":
				s.Read = now.Add(-time.Second)
			case "missing-read":
				s.Read = time.Time{}
			case "missing-system":
				s.CPU.System = 0
			}
			r := history.resources("id", s, received)
			if scenario == "valid" || scenario == "minute-interval" || scenario == "idle-interval" || scenario == "idle-delayed" {
				if r.CPUPercent == nil || *r.CPUPercent != 50 {
					t.Fatal(r)
				}
			} else if r.CPUPercent != nil || r.MemoryBytes == nil {
				t.Fatal("unusable CPU counters reported as a measurement", r)
			}
			if scenario == "older-read" || scenario == "same-read" {
				if !history.samples["id"].read.Equal(now) {
					t.Fatal("late response overwrote the latest baseline")
				}
			}
			if scenario == "cpu-reset" || scenario == "system-reset" {
				s.Read = s.Read.Add(time.Second)
				s.CPU.Usage.Total += 50
				s.CPU.System += 100
				if recovered := history.resources("id", s, received.Add(time.Second)); recovered.CPUPercent == nil || *recovered.CPUPercent != 50 {
					t.Fatal("sampling did not recover after a reset", recovered)
				}
			}
		})
	}
}

func TestStatsHistoryIsBoundedAndSafeForConcurrentReaders(t *testing.T) {
	var history StatsHistory
	now := time.Now()
	s := sampleStats()
	s.Read = now
	var wg sync.WaitGroup
	for i := range maxStatsSamples + 40 {
		wg.Go(func() { history.resources(fmt.Sprint(i), s, now) })
	}
	wg.Wait()
	if len(history.samples) != maxStatsSamples {
		t.Fatal("unbounded history", len(history.samples))
	}
	s.Read = now.Add(statsLifetime + time.Second)
	history.resources("new", s, s.Read)
	if len(history.samples) != 1 {
		t.Fatal("expired container histories retained", len(history.samples))
	}
}

func TestEmptyAndUnavailableStatsDoNotLookLikeMeasuredZeros(t *testing.T) {
	for _, status := range []int{200, 404, 500} {
		c := testClient(t, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(status); w.Write([]byte(`{}`)) })
		if _, err := c.Stats(context.Background(), "owned-id"); err == nil {
			t.Fatal("unavailable stats accepted", status)
		}
	}
}

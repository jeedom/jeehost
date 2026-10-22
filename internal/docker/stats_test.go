package docker

import (
	"context"
	"encoding/json"
	"net/http"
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

func TestResourcesAccountForMultipleCPUsAndCgroupCache(t *testing.T) {
	for _, version := range []string{"v1", "v2"} {
		t.Run(version, func(t *testing.T) {
			s := sampleStats()
			if version == "v1" {
				s.Memory.Stats = map[string]uint64{"total_inactive_file": 128 << 20, "inactive_file": 64 << 20}
			}
			r := s.resources()
			if r.CPUPercent == nil || *r.CPUPercent != 200 || r.CPUCount != 4 {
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
			case "per-cpu-fallback":
				if r.CPUPercent == nil || *r.CPUPercent != 100 {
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
		if r.Method != "GET" || r.URL.RequestURI() != "/v1.41/containers/owned-id/stats?stream=false" {
			t.Error(r.Method, r.URL)
		}
		s := sampleStats()
		s.Read = time.Date(2026, 10, 22, 12, 0, 0, 0, time.UTC)
		json.NewEncoder(w).Encode(s)
	})
	c.API = "/v1.41"
	r, err := c.Stats(context.Background(), "owned-id")
	if err != nil || r.CPUPercent == nil || *r.CPUPercent != 200 || r.SampledAt.IsZero() {
		t.Fatal(r, err)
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

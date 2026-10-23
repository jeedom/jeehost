package docker

import (
	"context"
	"errors"
	"net/url"
	"time"
)

// Resources describes this container, including all its child processes.
// CPU is normalized to the host's total logical CPU capacity: all cores are 100%.
// Nil measurements are unavailable, never a synthetic zero.
type Resources struct {
	CPUPercent       *float64  `json:"cpu_percent"`
	CPUCount         uint32    `json:"cpu_count"`
	MemoryBytes      *uint64   `json:"memory_bytes"`
	MemoryLimitBytes uint64    `json:"memory_limit_bytes"`
	MemoryPercent    *float64  `json:"memory_percent"`
	SampledAt        time.Time `json:"sampled_at"`
}

type cpuStats struct {
	Usage struct {
		Total  uint64   `json:"total_usage"`
		PerCPU []uint64 `json:"percpu_usage"`
	} `json:"cpu_usage"`
	System uint64 `json:"system_cpu_usage"`
	Online uint32 `json:"online_cpus"`
}

type containerStats struct {
	Read        time.Time `json:"read"`
	CPU         cpuStats  `json:"cpu_stats"`
	PreviousCPU cpuStats  `json:"precpu_stats"`
	Memory      struct {
		Usage *uint64           `json:"usage"`
		Limit uint64            `json:"limit"`
		Stats map[string]uint64 `json:"stats"`
	} `json:"memory_stats"`
}

func (s containerStats) resources() Resources {
	r := Resources{CPUCount: s.CPU.Online, MemoryLimitBytes: s.Memory.Limit, SampledAt: s.Read}
	if r.CPUCount == 0 {
		r.CPUCount = uint32(len(s.CPU.Usage.PerCPU))
	}
	if s.PreviousCPU.System > 0 && s.CPU.System > s.PreviousCPU.System && s.CPU.Usage.Total >= s.PreviousCPU.Usage.Total {
		// The system counter already includes every host CPU. Do not multiply
		// by their count (Docker CLI's per-core convention).
		value := min(float64(s.CPU.Usage.Total-s.PreviousCPU.Usage.Total)/float64(s.CPU.System-s.PreviousCPU.System)*100, 100)
		r.CPUPercent = &value
	}
	if s.Memory.Usage != nil {
		used := *s.Memory.Usage
		cache, ok := s.Memory.Stats["total_inactive_file"]
		if !ok {
			cache = s.Memory.Stats["inactive_file"]
		}
		if cache < used {
			used -= cache
		}
		r.MemoryBytes = &used
		if s.Memory.Limit > 0 {
			value := float64(used) / float64(s.Memory.Limit) * 100
			r.MemoryPercent = &value
		}
	}
	return r
}

func (c *Client) Stats(ctx context.Context, id string) (Resources, error) {
	var s containerStats
	// API >= 1.41 supports one-shot: avoid Docker's two-cycle wait for every
	// container. CPU is calculated from successive observations instead.
	err := c.jsonTimeout(ctx, "GET", c.API+"/containers/"+url.PathEscape(id)+"/stats?stream=false&one-shot=true", nil, &s, 2*time.Second)
	if err != nil {
		return Resources{}, err
	}
	var r Resources
	if c.StatsHistory != nil {
		r = c.StatsHistory.resources(id, s, time.Now())
	} else {
		r = s.resources()
	}
	if r.CPUPercent == nil && r.MemoryBytes == nil {
		return Resources{}, errors.New("mesures CPU/RAM non fournies par Docker")
	}
	return r, nil
}

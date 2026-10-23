package deploy

import (
	"context"
	"sync"
	"time"

	"github.com/jeedom/jeego/internal/docker"
)

// DiskResources counts owned persistent volumes, excluding image layers, Docker
// logs and shared read-only configuration. A missing measurement is never zero.
type DiskResources struct {
	Bytes     uint64    `json:"bytes"`
	SampledAt time.Time `json:"sampled_at"`
}

type diskSampler struct {
	mu        sync.RWMutex
	volumes   []docker.DiskVolume
	sampledAt time.Time
}

// Docker may scan large volumes for /system/df. Keep it outside the observation
// and watchdog loop, with one bounded request per minute for every browser.
func (m *Manager) RunDiskSampling(ctx context.Context) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		if ctx.Err() != nil {
			return
		}
		m.sampleDisk(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (m *Manager) sampleDisk(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	var volumes []docker.DiskVolume
	e, _, err := m.connectEngine(ctx)
	if err == nil {
		defer e.Close()
		if reader, ok := e.(interface {
			DiskUsage(context.Context) (docker.DiskUsage, error)
		}); ok {
			if usage, err := reader.DiskUsage(ctx); err == nil {
				volumes = usage.Volumes
			}
		}
	}
	m.disk.mu.Lock()
	m.disk.volumes, m.disk.sampledAt = volumes, m.Now()
	m.disk.mu.Unlock()
}

func (m *Manager) volumeResources(id string, expected map[string]string) *DiskResources {
	if m.disk == nil {
		return nil
	}
	m.disk.mu.RLock()
	defer m.disk.mu.RUnlock()
	if m.disk.sampledAt.IsZero() || m.Now().Sub(m.disk.sampledAt) > 2*time.Minute {
		return nil
	}
	result := &DiskResources{SampledAt: m.disk.sampledAt}
	for name, role := range expected {
		found := false
		for _, volume := range m.disk.volumes {
			if volume.Name != name {
				continue
			}
			if !owned(volume.Labels, id, role) || volume.UsageData == nil || volume.UsageData.Size < 0 {
				return nil
			}
			result.Bytes += uint64(volume.UsageData.Size)
			found = true
			break
		}
		if !found {
			return nil
		}
	}
	return result
}

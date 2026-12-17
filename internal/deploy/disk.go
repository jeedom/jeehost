package deploy

import (
	"context"
	"sync"
	"time"

	"github.com/jeedom/jeehost/internal/docker"
)

// DiskResources counts owned persistent volumes, excluding image layers, Docker
// logs and shared read-only configuration. A missing measurement is never zero.
type DiskResources struct {
	Bytes     uint64    `json:"bytes"`
	SampledAt time.Time `json:"sampled_at"`
}

type diskSampler struct {
	mu          sync.RWMutex
	volumes     []docker.DiskVolume
	sampledAt   time.Time
	attemptedAt time.Time
	validFor    time.Duration
}

// Docker may scan large volumes for /system/df. Keep it outside the observation
// and watchdog loop. Idle sampling stays periodic; a viewer can wake the timer,
// but cannot trigger more than one request per minute.
func (m *Manager) RunDiskSampling(ctx context.Context) {
	for {
		if ctx.Err() != nil {
			return
		}
		delay := m.diskSampleDelay()
		if delay <= 0 {
			m.sampleDisk(ctx)
			delay = m.diskSampleDelay()
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-m.DiskSamplingWake:
			timer.Stop()
		case <-timer.C:
		}
	}
}

func (m *Manager) diskInterval() time.Duration {
	if m.DiskSamplingInterval != nil {
		return max(time.Minute, m.DiskSamplingInterval())
	}
	return time.Minute
}

func (m *Manager) diskSampleDelay() time.Duration {
	m.disk.mu.RLock()
	last := m.disk.attemptedAt
	m.disk.mu.RUnlock()
	if last.IsZero() {
		return 0
	}
	return max(0, m.diskInterval()-m.Now().Sub(last))
}

func (m *Manager) sampleDisk(ctx context.Context) {
	interval := m.diskInterval()
	m.disk.mu.Lock()
	m.disk.attemptedAt = m.Now()
	m.disk.mu.Unlock()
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
	m.disk.validFor = interval + time.Minute
	m.disk.mu.Unlock()
}

func (m *Manager) volumeResources(id string, expected map[string]string) *DiskResources {
	if m.disk == nil {
		return nil
	}
	m.disk.mu.RLock()
	defer m.disk.mu.RUnlock()
	if !m.disk.freshAt(m.Now()) {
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

// externalVolumeResources counts the Docker volumes mounted by this container.
// Bind mounts are outside the Docker disk sample.
func (m *Manager) externalVolumeResources(mounts []docker.Mount) *DiskResources {
	wanted := make(map[string]struct{})
	for _, mount := range mounts {
		if mount.Type == "volume" {
			wanted[mount.Name] = struct{}{}
		}
	}
	if len(wanted) == 0 {
		return &DiskResources{SampledAt: m.Now()}
	}
	if m.disk == nil {
		return nil
	}
	m.disk.mu.RLock()
	defer m.disk.mu.RUnlock()
	if !m.disk.freshAt(m.Now()) {
		return nil
	}
	result := &DiskResources{SampledAt: m.disk.sampledAt}
	for _, volume := range m.disk.volumes {
		if _, ok := wanted[volume.Name]; !ok {
			continue
		}
		if volume.UsageData == nil || volume.UsageData.Size < 0 {
			return nil
		}
		size := uint64(volume.UsageData.Size)
		if size > ^uint64(0)-result.Bytes {
			return nil
		}
		result.Bytes += size
		delete(wanted, volume.Name)
		if len(wanted) == 0 {
			return result
		}
	}
	return nil
}

// Caller holds s.mu for reading.
func (s *diskSampler) freshAt(now time.Time) bool {
	return !s.sampledAt.IsZero() && now.Sub(s.sampledAt) <= max(2*time.Minute, s.validFor)
}

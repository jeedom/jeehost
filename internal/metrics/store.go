// Package metrics stores a bounded, rolling window of resource measurements.
package metrics

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jeedom/jeehost/internal/atomicfile"
)

const (
	Retention       = 24 * time.Hour
	Interval        = 5 * time.Minute
	MaxSamples      = 288
	MaxTargetBytes  = 512
	MaxFrameBytes   = 256000
	MaxStorageBytes = 100000000
)

// Even at maximum record size, all 288 records AND an atomic-write temporary
// occupy at most 73,984,000 bytes. No journal, database or sidecar grows outside
// this bound. Oversized records are rejected before any temporary is written.
type Values struct {
	CPU            *float64 `json:"cpu_percent"`
	Memory         *uint64  `json:"memory_bytes"`
	Disk           *uint64  `json:"disk_bytes"`
	BatteryPercent *int     `json:"battery_percent,omitempty"`
}

// SumResources aggregates CPU and RAM only when every member was measured.
func SumResources(values []Values) Values {
	if len(values) == 0 {
		return Values{}
	}
	cpu, memory := 0.0, uint64(0)
	result := Values{CPU: &cpu, Memory: &memory}
	for _, v := range values {
		if v.CPU == nil {
			result.CPU = nil
		} else {
			cpu += *v.CPU
		}
		if v.Memory == nil || ^uint64(0)-memory < *v.Memory {
			result.Memory = nil
		} else {
			memory += *v.Memory
		}
	}
	cpu = min(cpu, 100)
	return result
}

type Entity struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Kind string `json:"kind"`
}
type Measurement struct {
	Entity
	Values
}
type Frame struct {
	At           time.Time              `json:"at"`
	Measurements []Measurement          `json:"measurements"`
	Network      []InterfaceMeasurement `json:"network,omitempty"`
}
type TrafficValues struct {
	Receive  *float64 `json:"receive_bytes_per_second"`
	Transmit *float64 `json:"transmit_bytes_per_second"`
}
type InterfaceMeasurement struct {
	Name string `json:"name"`
	TrafficValues
}
type TrafficPoint struct {
	At time.Time `json:"at"`
	TrafficValues
}
type InterfaceHistory struct {
	Name   string         `json:"name"`
	Points []TrafficPoint `json:"points"`
}
type Point struct {
	At time.Time `json:"at"`
	Values
}
type History struct {
	Target          string             `json:"target"`
	Entities        []Entity           `json:"entities"`
	Points          []Point            `json:"points"`
	Network         []InterfaceHistory `json:"network"`
	From            time.Time          `json:"from"`
	To              time.Time          `json:"to"`
	IntervalSeconds int                `json:"interval_seconds"`
}
type record struct {
	name string
	at   time.Time
}
type Store struct {
	mu                 sync.Mutex
	dir                string
	now                func() time.Time
	nextPrune, lastNow time.Time
	latest             time.Time
}

func New(stateDir string) *Store {
	return &Store{dir: filepath.Join(stateDir, "metrics"), now: time.Now}
}

func (s *Store) records(now time.Time) ([]record, error) {
	entries, err := os.ReadDir(s.dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	records := make([]record, 0, min(len(entries), MaxSamples))
	for _, entry := range entries {
		name := entry.Name()
		stamp, parseErr := strconv.ParseInt(strings.TrimSuffix(name, ".json"), 10, 64)
		at := time.Unix(0, stamp).UTC()
		info, err := entry.Info()
		if err != nil {
			return nil, err
		}
		valid := parseErr == nil && name == fmt.Sprintf("%019d.json", stamp) && info.Mode().IsRegular() && info.Size() <= MaxFrameBytes && info.Size() > 0 && at.After(now.Add(-Retention)) && !at.After(now)
		if !valid {
			// This dedicated directory contains only samples and atomic-write remnants.
			// Never follow a symlink or recursively remove a foreign directory.
			if err := os.Remove(filepath.Join(s.dir, name)); err != nil {
				return nil, err
			}
			continue
		}
		records = append(records, record{name, at})
	}
	sort.Slice(records, func(i, j int) bool { return records[i].at.Before(records[j].at) })
	if len(records) > MaxSamples {
		for _, r := range records[:len(records)-MaxSamples] {
			if err := os.Remove(filepath.Join(s.dir, r.name)); err != nil {
				return nil, err
			}
		}
		records = records[len(records)-MaxSamples:]
	}
	s.latest = time.Time{}
	if len(records) > 0 {
		s.latest = records[len(records)-1].at
	}
	s.lastNow = now
	s.nextPrune = now.Add(Retention)
	if len(records) > 0 {
		s.nextPrune = records[0].at.Add(Retention)
	}
	return records, nil
}

// Prune is cheap between expiry deadlines and is called by the existing service
// loop even when Docker observation is unavailable or no browser is connected.
func (s *Store) Prune() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now().UTC()
	if !s.lastNow.IsZero() && !now.Before(s.lastNow) && now.Before(s.nextPrune) {
		return nil
	}
	_, err := s.records(now)
	return err
}
func (s *Store) Append(frame Frame) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now().UTC()
	// Active UI collection must not add filesystem work between buckets.
	if !s.latest.IsZero() && !now.Before(s.lastNow) && now.Before(s.nextPrune) && !frame.At.Before(s.latest) && frame.At.Unix()/int64(Interval/time.Second) == s.latest.Unix()/int64(Interval/time.Second) {
		return nil
	}
	records, err := s.records(now)
	if err != nil {
		return err
	}
	if frame.At.IsZero() || frame.At.After(now) || !frame.At.After(now.Add(-Retention)) {
		return errors.New("horodatage de métriques invalide")
	}
	if len(records) > 0 {
		latest := records[len(records)-1].at
		if frame.At.Unix()/int64(Interval/time.Second) <= latest.Unix()/int64(Interval/time.Second) {
			return nil
		}
	}
	data, err := json.Marshal(frame)
	if err != nil {
		return err
	}
	if len(data) > MaxFrameBytes {
		return errors.New("relevé de métriques trop volumineux")
	}
	// Delete before writing, so the temporary file is included in the hard bound.
	if len(records) == MaxSamples {
		if err := os.Remove(filepath.Join(s.dir, records[0].name)); err != nil {
			return err
		}
		records = records[1:]
	}
	path := filepath.Join(s.dir, fmt.Sprintf("%019d.json", frame.At.UnixNano()))
	if err := atomicfile.Write(path, data, 0600); err != nil {
		return err
	}
	s.latest = frame.At
	if len(records) == 0 {
		s.nextPrune = frame.At.Add(Retention)
	} else {
		s.nextPrune = records[0].at.Add(Retention)
	}
	return nil
}
func (s *Store) Read(target string) (History, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now().UTC()
	result := History{Target: target, From: now.Add(-Retention), To: now, IntervalSeconds: int(Interval / time.Second), Entities: []Entity{}, Points: []Point{}, Network: []InterfaceHistory{}}
	if target == "" {
		result.Target = "host"
	}
	records, err := s.records(now)
	if err != nil {
		return result, err
	}
	entities := map[string]Entity{"host": {ID: "host", Name: "Hôte", Kind: "host"}}
	network := map[string][]TrafficPoint{}
	for _, r := range records {
		f, err := os.Open(filepath.Join(s.dir, r.name))
		if err != nil {
			return result, err
		}
		var frame Frame
		data, err := io.ReadAll(io.LimitReader(f, MaxFrameBytes+1))
		f.Close()
		if err != nil {
			return result, err
		}
		if len(data) > MaxFrameBytes || json.Unmarshal(data, &frame) != nil || !frame.At.Equal(r.at) {
			// Discard an interrupted/corrupt record, while preserving healthy samples.
			if err := os.Remove(filepath.Join(s.dir, r.name)); err != nil {
				return result, err
			}
			continue
		}
		point := Point{At: frame.At}
		for _, m := range frame.Measurements {
			entities[m.ID] = m.Entity
			if m.ID == result.Target {
				point.Values = m.Values
			}
		}
		result.Points = append(result.Points, point)
		if result.Target == "host" {
			// Keep all interfaces aligned with the resource cursor. Old records,
			// disappeared interfaces and unavailable rates remain gaps, never zeroes.
			for name := range network {
				network[name] = append(network[name], TrafficPoint{At: frame.At})
			}
			for _, iface := range frame.Network {
				points, exists := network[iface.Name]
				if !exists {
					points = make([]TrafficPoint, len(result.Points))
					for i, p := range result.Points {
						points[i].At = p.At
					}
				}
				points[len(points)-1].TrafficValues = iface.TrafficValues
				network[iface.Name] = points
			}
		}
	}
	for name, points := range network {
		result.Network = append(result.Network, InterfaceHistory{Name: name, Points: points})
	}
	sort.Slice(result.Network, func(i, j int) bool { return result.Network[i].Name < result.Network[j].Name })
	for _, e := range entities {
		result.Entities = append(result.Entities, e)
	}
	sort.Slice(result.Entities, func(i, j int) bool {
		rank := func(e Entity) int {
			if e.ID == "host" {
				return 0
			}
			if e.ID == "jeedom" {
				return 1
			}
			return 2
		}
		a, b := result.Entities[i], result.Entities[j]
		if rank(a) != rank(b) {
			return rank(a) < rank(b)
		}
		if a.Name != b.Name {
			return a.Name < b.Name
		}
		return a.ID < b.ID
	})
	return result, nil
}

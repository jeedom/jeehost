package integration

import (
	"fmt"
	"maps"
	"math"
	"math/rand/v2"
	"net/http"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/jeedom/jeehost/internal/deploy"
	"github.com/jeedom/jeehost/internal/host"
	"github.com/jeedom/jeehost/internal/network"
	"github.com/jeedom/jeehost/internal/provision"
	"github.com/jeedom/jeehost/internal/tasks"
)

// The poller never starts an observation. Published maps are replaced, never
// edited, so a slow HTTP client cannot block the daemon's observation loop.
type SyncStore struct {
	mu              sync.Mutex
	revision, floor uint64
	states          map[string]any
	events          []syncEvent
	starts          map[string]time.Time
}

const syncHistory = 128

type syncEvent struct {
	ID       uint64 `json:"id"`
	At       int64  `json:"at"`
	Type     string `json:"type"`
	Key      string `json:"key,omitempty"`
	Value    string `json:"value"`
	Previous string `json:"previous,omitempty"`
	Task     string `json:"task,omitempty"`
}

type syncAlert struct {
	ID    string `json:"id"`
	Level string `json:"level"`
	Key   string `json:"key,omitempty"`
}

func NewSyncStore() *SyncStore {
	// A new process starts in a different range, including after clock rollback.
	// Keep the entire cursor representable as a JSON safe integer.
	base := rand.Uint64N(1<<51) + 1
	return &SyncStore{revision: base, floor: base, states: map[string]any{}}
}

func (s *SyncStore) record(e syncEvent) {
	s.revision++
	e.ID = s.revision
	e.At = time.Now().Unix()
	if len(s.events) == syncHistory {
		s.floor = s.events[0].ID
		s.events = s.events[1:]
	}
	s.events = append(s.events, e)
}

// A metric can change the snapshot without filling the transition history.
func (s *SyncStore) set(key string, value any, notify bool) {
	old, known := s.states[key]
	if known && reflect.DeepEqual(old, value) {
		return
	}
	s.states[key] = value
	s.revision++
	if notify && known {
		s.record(syncEvent{Type: key + ".changed", Previous: fmt.Sprint(old), Value: fmt.Sprint(value)})
	}
}

var syncName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:-]{0,127}$`)

func (s *SyncStore) Task(e tasks.Event) {
	if e.Status != "succeeded" && e.Status != "failed" && e.Status != "interrupted" {
		return
	}
	if !syncName.MatchString(e.Kind) || !syncName.MatchString(e.ID) {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.record(syncEvent{Type: "task.finished", Key: e.Kind, Task: e.ID, Value: e.Status})
}

func (s *SyncStore) Updates(health provision.UnattendedStatus, recommended bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if previous, ok := s.states["apt"].(provision.UnattendedStatus); ok && health.LastRun != nil && (previous.LastRun == nil || health.LastRun.After(*previous.LastRun)) {
		s.record(syncEvent{Type: "apt.completed", Value: health.Frequency})
	}
	s.set("apt", health, false)
	s.set("restart_recommended", recommended, false)
}

func (s *SyncStore) Network(p *network.PriorityReport, phase string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if phase != "" && syncName.MatchString(phase) {
		s.set("cellular", phase, true)
	}
	// Primary connectivity is checked separately from the modem route.
	if p == nil || p.Error != "" || p.CheckedAt.IsZero() {
		return
	}
	value := "offline"
	if p.ChecksDisabled {
		value = "disabled"
	} else if p.Online {
		value = "online"
	}
	s.set("internet", value, true)
	if p.Selected == "" || syncName.MatchString(p.Selected) {
		s.set("uplink", p.Selected, false)
	}
}

func (s *SyncStore) inventory(kind string, next map[string]string, starts map[string]time.Time) {
	key := kind + "s"
	if previous, known := s.states[key].(map[string]string); known {
		for _, id := range slices.Sorted(maps.Keys(next)) {
			value := next[id]
			if previous[id] != value {
				s.record(syncEvent{Type: kind + ".changed", Key: id, Previous: previous[id], Value: value})
			} else if kind == "container" && value == "running" && !starts[id].IsZero() && !s.starts[id].IsZero() && starts[id].After(s.starts[id]) {
				s.record(syncEvent{Type: "container.restarted", Key: id, Value: value})
			}
		}
		for _, id := range slices.Sorted(maps.Keys(previous)) {
			if _, exists := next[id]; !exists {
				s.record(syncEvent{Type: kind + ".changed", Key: id, Previous: previous[id], Value: "removed"})
			}
		}
	}
	s.set(key, next, false)
}

func (s *SyncStore) Observe(h host.Info, jeedom deploy.Report, services []deploy.ServiceStatus, external deploy.ExternalReport) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := h.Resources
	if r.CPUPercent != nil {
		s.set("cpu", int(math.Round(*r.CPUPercent)), false)
	}
	if r.MemoryPercent != nil {
		s.set("memory", int(math.Round(*r.MemoryPercent)), false)
	}
	if h.TotalBytes > 0 {
		s.set("disk", int(100*float64(h.UsedBytes)/float64(h.TotalBytes)), false)
	}
	if r.Temperature != nil {
		s.set("temperature", *r.Temperature, false)
	}
	if r.BatteryPercent != nil {
		s.set("battery", *r.BatteryPercent, true)
	}
	if r.Power != "" {
		s.set("power", r.Power, true)
	}
	s.set("reboot", h.RebootRequired, false)

	managed, containers := map[string]string{}, map[string]string{}
	starts := map[string]time.Time{}
	add := func(name, status string, started time.Time) {
		if syncName.MatchString(name) && syncName.MatchString(status) {
			containers[name] = status
			starts[name] = started
		}
	}
	if jeedom.ContainerStatus != "" && jeedom.ContainerStatus != "absent" {
		add("jeehost-jeedom", jeedom.ContainerStatus, jeedom.StartedAt)
	}
	// A busy catalog is not an authoritative list of removals.
	for _, svc := range services {
		if svc.ObservationBusy || svc.MutationBusy || svc.Status == "busy" {
			return
		}
		if !svc.Installed || svc.Removed || !syncName.MatchString(svc.ID) {
			continue
		}
		status := svc.Status
		if svc.Error != "" || !syncName.MatchString(status) {
			status = "error"
		}
		managed[svc.ID] = status
		for _, c := range svc.Containers {
			add(c.Name, c.Status, c.StartedAt)
		}
	}
	s.inventory("service", managed, nil)
	if external.Busy || external.Error != "" || jeedom.Error != "" {
		return
	}
	for _, c := range external.Containers {
		add(c.Name, c.Status, c.StartedAt)
	}
	s.inventory("container", containers, starts)
	s.starts = starts
}

func syncAlerts(states map[string]any) []syncAlert {
	alerts := []syncAlert{}
	warn := func(id string, active bool) {
		if active {
			alerts = append(alerts, syncAlert{ID: id, Level: "warning"})
		}
	}
	if apt, ok := states["apt"].(provision.UnattendedStatus); ok {
		warn("apt.lists.overdue", apt.Enabled && apt.ListsOverdue)
		warn("apt.upgrade.overdue", apt.Enabled && apt.RunOverdue)
		warn("apt.inactive", apt.Enabled && !apt.Active)
	}
	warn("reboot.required", states["reboot"] == true)
	warn("restart.recommended", states["restart_recommended"] == true && states["reboot"] != true)
	disk, _ := states["disk"].(int)
	warn("disk.full", disk >= 90)
	services, _ := states["services"].(map[string]string)
	for _, id := range slices.Sorted(maps.Keys(services)) {
		switch services[id] {
		case "missing", "dead", "error", "conflict", "restarting":
			alerts = append(alerts, syncAlert{ID: "service.error", Level: "warning", Key: id})
		}
	}
	return alerts
}

func (a *API) syncState(w http.ResponseWriter, r *http.Request) {
	s := a.options.Sync
	if s == nil {
		fail(w, 503, "unavailable", "Synchronisation indisponible")
		return
	}
	var since uint64
	if query := r.URL.Query(); query.Has("since") {
		n, err := strconv.ParseUint(query.Get("since"), 10, 64)
		if err != nil || len(query["since"]) != 1 {
			fail(w, 400, "invalid_cursor", "Révision invalide")
			return
		}
		since = n
	}
	s.mu.Lock()
	revision := s.revision
	if since == revision {
		s.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
		return
	}
	reset := since < s.floor || since > revision
	events := []syncEvent{}
	if !reset {
		for _, event := range s.events {
			if event.ID > since {
				events = append(events, event)
			}
		}
	}
	states := maps.Clone(s.states)
	s.mu.Unlock()
	reply(w, 200, map[string]any{"revision": revision, "reset": reset, "states": states, "alerts": syncAlerts(states), "events": events})
}

package integration

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/jeedom/jeehost/internal/deploy"
	"github.com/jeedom/jeehost/internal/host"
	"github.com/jeedom/jeehost/internal/network"
	"github.com/jeedom/jeehost/internal/provision"
	"github.com/jeedom/jeehost/internal/tasks"
)

func TestSyncCursorAndPassiveReads(t *testing.T) {
	s := NewSyncStore()
	h := New(Options{Sync: s, Authenticate: func(key string) bool { return key == testKey }, ManagementActivity: func() { t.Fatal("poll activated collection") }})
	type result struct {
		Revision uint64
		Reset    bool
		Alerts   []syncAlert
		Events   []syncEvent
		States   map[string]any
	}
	read := func(query string, code int) result {
		t.Helper()
		w := request(h, "GET", "/api/v1/sync"+query, "", map[string]string{"Authorization": "Bearer " + testKey})
		var r result
		if w.Code != code || (code == 204 && w.Body.Len() != 0) || strings.Contains(w.Body.String(), "private") || (code == 200 && json.Unmarshal(w.Body.Bytes(), &r) != nil) {
			t.Fatal(w.Code, w.Body)
		}
		return r
	}
	read("?since=abc", 400)
	read("?since=0&since=0", 400)
	apt := provision.UnattendedStatus{Enabled: true, Active: true, Frequency: "weekly", RunOverdue: true}
	s.Updates(apt, true)
	first := read("", 200)
	if !first.Reset || len(first.Alerts) != 2 || len(first.Events) != 0 {
		t.Fatal(first)
	}
	cursor := fmt.Sprintf("?since=%d", first.Revision)
	s.Updates(apt, true)
	s.Task(tasks.Event{Kind: "service:restart", ID: "abc", Status: "running", Message: "private"})
	read(cursor, 204)
	s.Task(tasks.Event{Kind: "service:restart", ID: "abc", Status: "succeeded", Message: "private"})
	now := time.Now()
	apt.LastRun = &now
	apt.RunOverdue = false
	s.Updates(apt, false)
	next := read(cursor, 200)
	if next.Reset || len(next.Alerts) != 0 || len(next.Events) != 2 || next.Events[0].Type != "task.finished" || next.Events[1].Type != "apt.completed" {
		t.Fatal(next)
	}
	if len(read(cursor, 200).Events) != 2 {
		t.Fatal("read consumed events")
	}
	read(fmt.Sprintf("?since=%d", next.Revision), 204)
	for i := 0; i <= syncHistory; i++ {
		s.Task(tasks.Event{Kind: "update", ID: "abc", Status: "failed"})
	}
	for _, q := range []string{cursor, "?since=0", "?since=9007199254740991"} {
		if r := read(q, 200); !r.Reset || len(r.Events) != 0 || r.States["apt"] == nil {
			t.Fatal(r)
		}
	}
}

func TestSyncTransitions(t *testing.T) {
	s := NewSyncStore()
	start := time.Now()
	services := []deploy.ServiceStatus{{ID: "mqtt", Status: "running", Installed: true, Containers: []deploy.ServiceContainerStatus{{Name: "broker", Status: "running", StartedAt: start}}}}
	h := host.Info{TotalBytes: 100, UsedBytes: 95, RebootRequired: true, Resources: host.Resources{Power: "mains"}}
	observe := func() { s.Observe(h, deploy.Report{}, services, deploy.ExternalReport{}) }
	observe()
	s.Network(&network.PriorityReport{Online: true, CheckedAt: start}, "standby")
	if len(s.events) != 0 || len(syncAlerts(s.states)) != 2 {
		t.Fatal(s.events, s.states)
	}
	services[0].ObservationBusy = true
	services[0].Status = "missing"
	observe()
	if len(s.events) != 0 {
		t.Fatal("busy observation consumed")
	}
	services[0].ObservationBusy = false
	services[0].Containers[0].StartedAt = start.Add(time.Minute)
	h.Resources.Power = "battery"
	observe()
	s.Network(&network.PriorityReport{CheckedAt: start}, "fallback")
	if len(s.events) != 5 || len(syncAlerts(s.states)) != 3 || s.events[2].Type != "container.restarted" {
		t.Fatal(s.events)
	}
	services = nil
	observe()
	if len(s.events) != 7 || len(syncAlerts(s.states)) != 2 {
		t.Fatal(s.events)
	}
}

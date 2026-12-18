// Package tasks persists the lifecycle of operations before executing them.
package tasks

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/jeedom/jeehost/internal/atomicfile"
	"github.com/jeedom/jeehost/internal/docker"
	"github.com/jeedom/jeehost/internal/lock"
)

type Task struct {
	RegistryUnavailable bool       `json:"registry_unavailable,omitempty"`
	SchemaVersion       int        `json:"schema_version"`
	ID                  string     `json:"id"`
	Kind                string     `json:"kind"`
	Status              string     `json:"status"`
	StartedAt           time.Time  `json:"started_at"`
	FinishedAt          *time.Time `json:"finished_at,omitempty"`
	Step                string     `json:"step"`
	Logs                []string   `json:"logs"`
	Error               string     `json:"error,omitempty"`
	ImagePullPercent    *int       `json:"image_pull_percent,omitempty"`
}

type Manager struct {
	Dir       string
	LockPath  string
	OnStep    func(string)
	OnEvent   func(Event)
	wg        sync.WaitGroup
	historyMu sync.Mutex
	history   map[string]historyEntry
}

type Progress struct {
	task      Task
	path      string
	onStep    func(string)
	onEvent   func(Event)
	transient bool
}

// ID identifies the task executing this work, including nested service actions.
func (p *Progress) ID() string { return p.task.ID }

type Work func(context.Context, *Progress) error

// Event contains only the public task identity and message, never input or state.
type Event struct{ ID, Kind, Status, Message string }

func (p *Progress) event(status, message string) {
	if p.onEvent != nil {
		p.onEvent(Event{ID: p.task.ID, Kind: p.task.Kind, Status: status, Message: message})
	}
}

func New(stateDir, runtimeDir string) *Manager {
	return &Manager{Dir: filepath.Join(stateDir, "tasks"), LockPath: filepath.Join(runtimeDir, "operation.lock")}
}

func valid(t Task) bool {
	b, err := hex.DecodeString(t.ID)
	return err == nil && len(b) == 16 && t.SchemaVersion == 1 && t.Kind != "" && !t.StartedAt.IsZero() && t.Logs != nil && len(t.Logs) <= 100 &&
		((t.Status == "running" && t.FinishedAt == nil) || ((t.Status == "succeeded" || t.Status == "failed" || t.Status == "interrupted") && t.FinishedAt != nil))
}

// List reports corrupt records rather than replacing them with empty state.
func (m *Manager) List() ([]Task, error) {
	m.historyMu.Lock()
	defer m.historyMu.Unlock()
	entries, err := os.ReadDir(m.Dir)
	if err != nil {
		m.history = nil
	}
	if errors.Is(err, os.ErrNotExist) {
		return []Task{}, nil
	}
	if err != nil {
		return nil, err
	}
	result := make([]Task, 0, len(entries))
	cache := make(map[string]historyEntry, min(len(entries), HistoryMaxCount))
	var cachedBytes int64
	var problems []error
	for _, e := range entries {
		if e.IsDir() || filepath.Ext(e.Name()) != ".json" {
			continue
		}
		path := filepath.Join(m.Dir, e.Name())
		info, statErr := e.Info()
		cached, found := m.history[path]
		var t Task
		var err error
		if statErr == nil && found && sameHistoryFile(info, cached.info) {
			t = cached.task
		} else {
			err = atomicfile.ReadJSON(path, &t)
		}
		if errors.Is(err, os.ErrNotExist) {
			continue // Retention may remove a completed task during a status read.
		}
		if err != nil || !valid(t) || e.Name() != t.ID+".json" {
			problems = append(problems, fmt.Errorf("historique invalide : %s", e.Name()))
			continue
		}
		if statErr == nil && info.Mode().IsRegular() && len(cache) < HistoryMaxCount && cachedBytes+info.Size() <= HistoryMaxBytes {
			cache[path] = historyEntry{info: info, task: t}
			cachedBytes += info.Size()
		}
		result = append(result, cloneTask(t))
	}
	m.history = cache
	sort.Slice(result, func(i, j int) bool { return result[i].StartedAt.After(result[j].StartedAt) })
	return result, errors.Join(problems...)
}

type ImageInstallStatus struct {
	TaskID              string
	FailedTaskID        string
	Percent             int
	Pulling             bool
	RegistryUnavailable bool
	OtherFailure        bool
}

// InstallImageStatus includes the preceding failure while a retry is starting.
// A new pull at zero percent is not evidence that the registry is reachable again.
func (m *Manager) InstallImageStatus() (status ImageInstallStatus) {
	items, _ := m.List()
	for _, task := range items {
		if task.Kind != "install-full" {
			continue
		}
		if task.Status != "running" {
			if task.Status == "failed" {
				status.FailedTaskID = task.ID
			}
			status.RegistryUnavailable = task.RegistryUnavailable && status.Percent == 0
			status.OtherFailure = status.TaskID == "" && task.Status == "failed" && !task.RegistryUnavailable
			return status
		}
		status.TaskID = task.ID
		if task.ImagePullPercent != nil {
			l, err := lock.AcquireRead(m.LockPath)
			if err == nil {
				l.Close()
			} else if errors.Is(err, lock.ErrBusy) {
				status.Percent, status.Pulling = *task.ImagePullPercent, true
			}
		}
	}
	return status
}

func (m *Manager) Recover() error {
	l, err := lock.Acquire(m.LockPath)
	if errors.Is(err, lock.ErrBusy) {
		return nil
	} // Another CLI process owns its live task.
	if err != nil {
		return err
	}
	defer l.Close()
	items, err := m.List()
	if err != nil {
		return err
	}
	for _, t := range items {
		if t.Status != "running" {
			continue
		}
		now := time.Now().UTC()
		t.ImagePullPercent = nil
		t.Status, t.Error, t.FinishedAt = "interrupted", "Opération interrompue. Aucun nouvel essai automatique ; consulter les étapes avant de relancer.", &now
		if err := atomicfile.WriteJSON(filepath.Join(m.Dir, t.ID+".json"), t); err != nil {
			return err
		}
		if m.OnEvent != nil {
			m.OnEvent(Event{ID: t.ID, Kind: t.Kind, Status: t.Status, Message: t.Error})
		}
	}
	m.pruneHistory(time.Now().UTC())
	return nil
}

func (p *Progress) Step(message string) error {
	p.task.ImagePullPercent = nil
	return p.record(message, false)
}

// Update replaces the previous transient progress line, preserving operation
// milestones even when a slow download emits hundreds of updates.
func (p *Progress) Update(message string) error {
	p.task.ImagePullPercent = nil
	return p.record(message, true)
}

// ImagePull keeps the start milestone and coalesces subsequent progress in the
// same atomic record consumed by the service, even when the CLI owns the task.
func (p *Progress) ImagePull(message string, percent int) error {
	updating := p.task.ImagePullPercent != nil
	p.task.ImagePullPercent = &percent
	return p.record(message, updating)
}

func (p *Progress) record(message string, transient bool) error {
	if len(message) > 512 {
		message = message[:512]
	}
	p.task.Step = message
	line := time.Now().UTC().Format(time.RFC3339) + " " + message
	if transient && p.transient && len(p.task.Logs) > 0 {
		p.task.Logs[len(p.task.Logs)-1] = line
	} else {
		p.task.Logs = append(p.task.Logs, line)
	}
	p.transient = transient
	if len(p.task.Logs) > 100 {
		p.task.Logs = p.task.Logs[len(p.task.Logs)-100:]
	}
	if err := atomicfile.WriteJSON(p.path, p.task); err != nil {
		return err
	}
	if p.onStep != nil {
		p.onStep(message)
	}
	if !transient {
		p.event("running", message)
	}
	return nil
}

func (m *Manager) prepare(kind string, condition func() (bool, error)) (*Progress, *lock.Lock, error) {
	l, err := lock.Acquire(m.LockPath)
	if err != nil {
		return nil, nil, err
	}
	if pending, err := m.PendingPower(); err != nil || pending != nil {
		l.Close()
		if err != nil {
			return nil, nil, err
		}
		return nil, nil, errors.New("arrêt ou redémarrage de l’hôte déjà programmé")
	}
	// An interrupted network transaction must be undone before any other mutation.
	if !strings.HasPrefix(kind, "network-") {
		if _, e := os.Lstat(filepath.Join(filepath.Dir(m.Dir), "network-pending.json")); !errors.Is(e, os.ErrNotExist) {
			l.Close()
			return nil, nil, errors.New("changement réseau en attente ; confirmez ou rétablissez le réseau avant une autre opération")
		}
	}
	items, err := m.List()
	if err != nil {
		l.Close()
		return nil, nil, err
	}
	// A previous process may have died after service startup. Do not hide it.
	for _, t := range items {
		if t.Status == "running" {
			l.Close()
			return nil, nil, errors.New("opération interrompue détectée ; redémarrez Jeehost pour réconcilier l'historique")
		}
	}
	if condition != nil {
		ready, err := condition()
		if err != nil || !ready {
			l.Close()
			return nil, nil, err
		}
	}
	id := make([]byte, 16)
	if _, err := rand.Read(id); err != nil {
		l.Close()
		return nil, nil, err
	}
	t := Task{SchemaVersion: 1, ID: hex.EncodeToString(id), Kind: kind, Status: "running", StartedAt: time.Now().UTC(), Step: "Préparation", Logs: []string{}}
	p := &Progress{task: t, path: filepath.Join(m.Dir, t.ID+".json"), onStep: m.OnStep, onEvent: m.OnEvent}
	if err := atomicfile.WriteJSON(p.path, t); err != nil {
		l.Close()
		return nil, nil, err
	}
	return p, l, nil
}

func (m *Manager) execute(ctx context.Context, p *Progress, work Work) (result Task, resultErr error) {
	defer func() {
		if r := recover(); r != nil {
			resultErr = errors.New("erreur interne pendant l'opération")
		}
		now := time.Now().UTC()
		p.task.ImagePullPercent = nil
		p.task.FinishedAt = &now
		p.task.Status = "succeeded"
		if resultErr != nil {
			p.task.Status, p.task.Error = "failed", resultErr.Error()
			p.task.RegistryUnavailable = errors.Is(resultErr, docker.ErrRegistryUnavailable)
		}
		resultErr = errors.Join(resultErr, atomicfile.WriteJSON(p.path, p.task))
		if resultErr != nil {
			p.event("failed", resultErr.Error())
		} else {
			p.event("succeeded", "Opération terminée")
		}
		result = p.task
		m.pruneHistory(now)
	}()
	resultErr = work(ctx, p)
	return
}

func (m *Manager) Run(ctx context.Context, kind string, work Work) (Task, error) {
	p, l, err := m.prepare(kind, nil)
	if err != nil {
		return Task{}, err
	}
	defer l.Close()
	return m.execute(ctx, p, work)
}

// Start uses the service context, never the browser request's context.
func (m *Manager) Start(ctx context.Context, kind string, work Work) (Task, error) {
	return m.StartWhen(ctx, kind, nil, work)
}

// StartWhen checks the current state under the same cross-process operation
// lock as work. A false condition produces no task or background mutation.
func (m *Manager) StartWhen(ctx context.Context, kind string, condition func() (bool, error), work Work) (Task, error) {
	p, l, err := m.prepare(kind, condition)
	if err != nil {
		return Task{}, err
	}
	if p == nil {
		return Task{}, nil
	}
	initial := p.task
	m.wg.Add(1)
	go func() { defer m.wg.Done(); defer l.Close(); _, _ = m.execute(ctx, p, work) }()
	return initial, nil
}

func (m *Manager) Wait() { m.wg.Wait() }

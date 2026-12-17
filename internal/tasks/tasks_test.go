package tasks

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jeedom/jeehost/internal/atomicfile"
	"github.com/jeedom/jeehost/internal/docker"
	"github.com/jeedom/jeehost/internal/lock"
)

func manager(t *testing.T) *Manager {
	t.Helper()
	root := t.TempDir()
	return New(filepath.Join(root, "state"), filepath.Join(root, "run"))
}

func TestExclusiveDurableTaskAndRecovery(t *testing.T) {
	m := manager(t)
	other := &Manager{Dir: m.Dir, LockPath: m.LockPath}
	entered := make(chan struct{})
	release := make(chan struct{})
	task, err := m.Start(context.Background(), "diagnostic", func(ctx context.Context, p *Progress) error { close(entered); <-release; return p.Step("Terminé") })
	if err != nil {
		t.Fatal(err)
	}
	<-entered
	if task.Status != "running" {
		t.Fatal(task)
	}
	if _, err := other.Run(context.Background(), "other", nil); !errors.Is(err, lock.ErrBusy) {
		t.Fatalf("concurrent task accepted: %v", err)
	}
	if err := other.Recover(); err != nil {
		t.Fatal(err)
	}
	list, _ := m.List()
	if len(list) != 1 || list[0].Status != "running" {
		t.Fatal("live task recovered")
	}
	close(release)
	m.Wait()
	list, err = m.List()
	if err != nil || list[0].Status != "succeeded" || list[0].FinishedAt == nil {
		t.Fatalf("not durable: %+v %v", list, err)
	}
	stale := list[0]
	stale.Status = "running"
	stale.FinishedAt = nil
	if err := atomicfile.WriteJSON(filepath.Join(m.Dir, stale.ID+".json"), stale); err != nil {
		t.Fatal(err)
	}
	if err := other.Recover(); err != nil {
		t.Fatal(err)
	}
	list, _ = m.List()
	if list[0].Status != "interrupted" || list[0].FinishedAt == nil {
		t.Fatal("stale operation not marked interrupted")
	}
}

func TestCorruptHistoryBlocksNewOperationsWithoutOverwrite(t *testing.T) {
	m := manager(t)
	if err := os.MkdirAll(m.Dir, 0700); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(m.Dir, "broken.json")
	broken := `{"schema_version":1}`
	if err := os.WriteFile(p, []byte(broken), 0600); err != nil {
		t.Fatal(err)
	}
	if err := m.Recover(); err == nil {
		t.Fatal("bad history ignored")
	}
	if _, err := m.Run(context.Background(), "diagnostic", func(context.Context, *Progress) error { return nil }); err == nil {
		t.Fatal("operation accepted")
	}
	b, _ := os.ReadFile(p)
	if string(b) != broken {
		t.Fatal("history overwritten")
	}
}

func TestIncompleteTaskRecordIsRejected(t *testing.T) {
	m := manager(t)
	_, err := m.Run(context.Background(), "diagnostic", func(context.Context, *Progress) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	items, _ := m.List()
	record := items[0]
	record.Logs = nil
	if err := atomicfile.WriteJSON(filepath.Join(m.Dir, record.ID+".json"), record); err != nil {
		t.Fatal(err)
	}
	if _, err := m.List(); err == nil {
		t.Fatal("incomplete record accepted")
	}
}

func TestBoundedLogsFailuresAndPanicsReleaseLock(t *testing.T) {
	m := manager(t)
	task, err := m.Run(context.Background(), "diagnostic", func(ctx context.Context, p *Progress) error {
		for range 105 {
			if err := p.Step(strings.Repeat("x", 1000)); err != nil {
				return err
			}
		}
		return errors.New("failure")
	})
	if err == nil || task.Status != "failed" || len(task.Logs) != 100 || len(task.Step) != 512 {
		t.Fatalf("unexpected: %+v %v", task, err)
	}
	_, err = m.Run(context.Background(), "panic", func(context.Context, *Progress) error { panic("secret") })
	if err == nil || strings.Contains(err.Error(), "secret") {
		t.Fatal("panic not sanitized")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if _, err := m.Run(ctx, "next", func(context.Context, *Progress) error { return nil }); err != nil {
		t.Fatal("lock not released", err)
	}
}

func TestConditionalTaskChecksAndActsUnderOneLock(t *testing.T) {
	m := manager(t)
	work := func(context.Context, *Progress) error {
		if l, err := lock.Acquire(m.LockPath); !errors.Is(err, lock.ErrBusy) {
			if l != nil {
				l.Close()
			}
			return errors.New("operation lock released before action")
		}
		return nil
	}
	condition := func(ready bool) func() (bool, error) {
		return func() (bool, error) {
			if l, err := lock.Acquire(m.LockPath); !errors.Is(err, lock.ErrBusy) {
				if l != nil {
					l.Close()
				}
				return false, errors.New("condition outside operation lock")
			}
			return ready, nil
		}
	}
	if task, err := m.StartWhen(context.Background(), "conditional", condition(false), work); err != nil || task.ID != "" {
		t.Fatal(task, err)
	}
	items, err := m.List()
	if err != nil || len(items) != 0 {
		t.Fatal("no-op created a task", items, err)
	}
	if _, err = m.StartWhen(context.Background(), "conditional", condition(true), work); err != nil {
		t.Fatal(err)
	}
	m.Wait()
	items, err = m.List()
	if err != nil || len(items) != 1 || items[0].Status != "succeeded" {
		t.Fatal(items, err)
	}
}

func TestTransientProgressIsLiveAndPreservesMilestones(t *testing.T) {
	m := manager(t)
	var messages []string
	m.OnStep = func(message string) {
		messages = append(messages, message)
		items, err := m.List()
		if err != nil || len(items) != 1 || items[0].Status != "running" || items[0].Step != message {
			t.Fatal("observer called before progress persisted", items, err)
		}
	}
	task, err := m.Run(context.Background(), "install-full", func(_ context.Context, p *Progress) error {
		if err := p.Step("Téléchargement de l'image épinglée"); err != nil {
			return err
		}
		for range 150 {
			if err := p.Update("Téléchargement : 50 %"); err != nil {
				return err
			}
		}
		if err := p.Step("Vérification des volumes"); err != nil {
			return err
		}
		if err := p.Update("Initialisation de Jeedom"); err != nil {
			return err
		}
		return nil
	})
	if err != nil || len(task.Logs) != 4 || len(messages) != 153 {
		t.Fatal(task, messages, err)
	}
	for i, want := range []string{"image épinglée", "50 %", "Vérification des volumes", "Initialisation"} {
		if !strings.Contains(task.Logs[i], want) {
			t.Fatal("milestone lost", task.Logs)
		}
	}
}

func TestTaskEventsAreDurableAndSkipTransientProgress(t *testing.T) {
	m := manager(t)
	var events []Event
	m.OnEvent = func(e Event) {
		items, err := m.List()
		if err != nil || len(items) != 1 || items[0].ID != e.ID || items[0].Status != e.Status {
			t.Fatal("notification before persistence", items, e, err)
		}
		events = append(events, e)
	}
	_, err := m.Run(context.Background(), "network-manager-install", func(ctx context.Context, p *Progress) error {
		if err := p.Step("Préparation"); err != nil {
			return err
		}
		return p.Update("Téléchargement 10 %")
	})
	if err != nil || len(events) != 2 || events[0].Message != "Préparation" || events[1].Status != "succeeded" {
		t.Fatal(events, err)
	}
	m = manager(t)
	events = nil
	m.OnEvent = func(e Event) { events = append(events, e) }
	if _, err = m.Run(context.Background(), "cellular-reconcile", func(context.Context, *Progress) error { return errors.New("Internet 4G non confirmé") }); err == nil || len(events) != 1 || events[0].Status != "failed" {
		t.Fatal(events, err)
	}
}

func TestRegistryIndicatorSurvivesRetryUntilActualProgress(t *testing.T) {
	m := manager(t)
	var failedID string
	check := func(pct int, active, failed bool) {
		t.Helper()
		status := m.InstallImageStatus()
		p, a, f := status.Percent, status.Pulling, status.RegistryUnavailable
		if p != pct || a != active || f != failed || status.FailedTaskID != failedID {
			t.Fatalf("status %d %v %v, want %d %v %v", p, a, f, pct, active, failed)
		}
	}
	ctx := context.Background()
	first, err := m.Run(ctx, "install-full", func(context.Context, *Progress) error { return docker.ErrRegistryUnavailable })
	if !errors.Is(err, docker.ErrRegistryUnavailable) {
		t.Fatal(err)
	}
	failedID = first.ID
	check(0, false, true)
	_, err = m.Run(ctx, "install-full", func(_ context.Context, p *Progress) error {
		check(0, false, true)
		if err := p.ImagePull("début", 0); err != nil {
			return err
		}
		check(0, true, true)
		if err := p.ImagePull("réception", 12); err != nil {
			return err
		}
		check(12, true, false)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	failedID = ""
	check(0, false, false)
}

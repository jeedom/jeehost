package update

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/jeedom/jeehost/internal/atomicfile"
	"github.com/jeedom/jeehost/internal/config"
	"github.com/jeedom/jeehost/internal/lock"
	"github.com/jeedom/jeehost/internal/tasks"
)

type WorkerRequest struct {
	SchemaVersion int        `json:"schema_version"`
	ID            string     `json:"id"`
	Version       string     `json:"version"`
	Channel       Channel    `json:"channel,omitempty"`
	StartedAt     time.Time  `json:"started_at"`
	FinishedAt    *time.Time `json:"finished_at,omitempty"`
	Status        string     `json:"status"`
	Error         string     `json:"error,omitempty"`
	Automatic     bool       `json:"automatic,omitempty"`
}

type WebStatus struct {
	Channel   Channel          `json:"channel"`
	Enabled   bool             `json:"enabled"`
	Reason    string           `json:"reason,omitempty"`
	State     string           `json:"state"`
	Result    Result           `json:"result"`
	CheckedAt *time.Time       `json:"checked_at,omitempty"`
	Error     string           `json:"error,omitempty"`
	Worker    *WorkerRequest   `json:"worker,omitempty"`
	Automatic *AutomaticStatus `json:"automatic,omitempty"`
}

type WorkerLauncher interface {
	Busy(context.Context) (bool, error)
	Launch(context.Context, string, string) error
}

type WebController struct {
	Tasks        *tasks.Manager
	Launcher     WorkerLauncher
	CheckVersion func(context.Context, Channel) (Result, error)
	ReceiptPath  string
	Reason       string
	Automatic    *Automatic
	mu           sync.Mutex
	state        WebStatus
}

func NewWebController(m *tasks.Manager, reason string) *WebController {
	c := &WebController{Tasks: m, Launcher: DetachedSystemd{}, ReceiptPath: filepath.Join(filepath.Dir(m.Dir), "self-update-worker.json"), Reason: reason,
		CheckVersion: func(ctx context.Context, channel Channel) (Result, error) {
			token, err := ReadTokenFile(TokenPath)
			if err != nil {
				return Result{}, err
			}
			return Default(token, channel).Check(ctx)
		}, state: WebStatus{State: "idle"}}
	c.Automatic = newAutomatic(c)
	return c
}

func readRequest(path string) (WorkerRequest, error) {
	var r WorkerRequest
	if err := atomicfile.ReadJSON(path, &r); err != nil {
		return r, err
	}
	b, err := hex.DecodeString(r.ID)
	if _, e := parseVersion(r.Version); e != nil || r.Channel.Validate() != nil || err != nil || len(b) != 16 || r.SchemaVersion != 1 || r.StartedAt.IsZero() ||
		!((r.Status == "starting" || r.Status == "running") && r.FinishedAt == nil || (r.Status == "succeeded" || r.Status == "failed") && r.FinishedAt != nil) {
		return r, errors.New("état du processus de mise à jour invalide ; fichier conservé")
	}
	return r, nil
}

func (c *WebController) Status() WebStatus {
	c.mu.Lock()
	s := c.state
	c.mu.Unlock()
	s.Enabled = c.Reason == ""
	s.Reason = c.Reason
	channel, err := ReadChannel(filepath.Dir(c.Tasks.Dir))
	if err != nil {
		s.Enabled, s.Reason = false, err.Error()
	} else if s.Channel != channel {
		// A CLI change invalidates the UI's cached release immediately.
		s = WebStatus{Enabled: s.Enabled, Reason: s.Reason, State: "idle", Channel: channel}
	}
	if c.Automatic != nil {
		automatic := c.Automatic.Status()
		s.Automatic = &automatic
	}
	r, err := readRequest(c.ReceiptPath)
	if errors.Is(err, os.ErrNotExist) {
		return s
	}
	if err != nil {
		s.Enabled = false
		s.Reason = err.Error()
		return s
	}
	if r.Status == "starting" || r.Status == "running" {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		busy, e := c.Launcher.Busy(ctx)
		cancel()
		if e != nil {
			s.Enabled = false
			s.Reason = e.Error()
		} else if !busy && time.Since(r.StartedAt) > 10*time.Second {
			r.Status = "failed"
			r.Error = "Le processus de mise à jour a été interrompu ; consultez l'historique avant de réessayer."
		}
	}
	r.Error = storedUpdateError(r.Error)
	s.Worker = &r
	return s
}

// Checks are asynchronous and use the service lifetime, not the browser's request.
func (c *WebController) Check(ctx context.Context, channel Channel) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.Reason != "" {
		return errors.New(c.Reason)
	}
	if c.state.State == "checking" {
		return lock.ErrBusy
	}
	current, err := ReadChannel(filepath.Dir(c.Tasks.Dir))
	if err != nil {
		return err
	}
	if channel == "" {
		channel = current
	}
	if err := channel.Validate(); err != nil {
		return err
	}
	if channel != current {
		if err := SaveChannel(filepath.Dir(c.Tasks.Dir), filepath.Dir(c.Tasks.LockPath), channel); err != nil {
			return err
		}
	}
	c.state = WebStatus{State: "checking", Channel: channel}
	go func() {
		checkCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
		defer cancel()
		result, err := c.CheckVersion(checkCtx, channel)
		if err == nil && channel == Stable && c.Automatic != nil {
			if clearErr := c.Automatic.clearCheckError(); clearErr != nil {
				slog.Warn("Impossible d’effacer l’erreur du contrôle automatique de Jeehost", "error", clearErr)
			}
		}
		now := time.Now().UTC()
		c.mu.Lock()
		defer c.mu.Unlock()
		c.state = WebStatus{State: "current", Channel: channel, Result: result, CheckedAt: &now}
		if err != nil {
			c.state.State = "error"
			c.state.Error = err.Error()
		} else if result.Available {
			c.state.State = "available"
		}
	}()
	return nil
}

func (c *WebController) Start(ctx context.Context, version string, channel Channel) (WorkerRequest, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.startLocked(ctx, version, channel, false)
}

func (c *WebController) startLocked(ctx context.Context, version string, channel Channel, automatic bool) (WorkerRequest, error) {
	if c.Reason != "" {
		return WorkerRequest{}, errors.New(c.Reason)
	}
	if _, err := parseVersion(version); err != nil {
		return WorkerRequest{}, errors.New("version demandée invalide")
	}
	current, err := ReadChannel(filepath.Dir(c.Tasks.Dir))
	if err != nil {
		return WorkerRequest{}, err
	}
	if channel == "" {
		channel = current
	}
	if err := channel.Validate(); err != nil {
		return WorkerRequest{}, err
	}
	if channel != current || c.state.Channel != channel || c.state.State != "available" || c.state.Result.Latest != version || c.state.CheckedAt == nil || time.Since(*c.state.CheckedAt) > 15*time.Minute {
		return WorkerRequest{}, errors.New("vérifiez les mises à jour avant de lancer l'installation")
	}
	launchLock, err := lock.Acquire(filepath.Join(filepath.Dir(c.Tasks.LockPath), "self-update-launch.lock"))
	if err != nil {
		return WorkerRequest{}, err
	}
	defer launchLock.Close()
	busy, err := c.Launcher.Busy(ctx)
	if err != nil {
		return WorkerRequest{}, err
	}
	if busy {
		return WorkerRequest{}, lock.ErrBusy
	}
	// The shared lock is a preflight. The detached worker acquires and keeps it
	// for the real update; a CLI winning the handoff is reported as busy, never run concurrently.
	op, err := lock.Acquire(c.Tasks.LockPath)
	if err != nil {
		return WorkerRequest{}, err
	}
	current, err = ReadChannel(filepath.Dir(c.Tasks.Dir))
	if err != nil || current != channel {
		op.Close()
		return WorkerRequest{}, errors.New("le canal a changé ; vérifiez à nouveau les mises à jour")
	}
	if automatic {
		stateDir, _ := c.Automatic.paths()
		s, err := readAutomatic(stateDir)
		if err == nil {
			err = automaticEligible(s, c.state.Result, c.Automatic.Now())
		}
		if err != nil {
			op.Close()
			return WorkerRequest{}, err
		}
	}
	items, err := c.Tasks.List()
	if err != nil {
		op.Close()
		return WorkerRequest{}, err
	}
	for _, t := range items {
		if t.Status == "running" {
			op.Close()
			return WorkerRequest{}, lock.ErrBusy
		}
	}
	if _, err := readRequest(c.ReceiptPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		op.Close()
		return WorkerRequest{}, err
	}
	id := make([]byte, 16)
	if _, err := rand.Read(id); err != nil {
		op.Close()
		return WorkerRequest{}, err
	}
	r := WorkerRequest{SchemaVersion: 1, ID: hex.EncodeToString(id), Version: version, Channel: channel, StartedAt: time.Now().UTC(), Status: "starting", Automatic: automatic}
	if err := atomicfile.WriteJSON(c.ReceiptPath, r); err != nil {
		op.Close()
		return WorkerRequest{}, err
	}
	op.Close()
	if err := c.Launcher.Launch(ctx, r.ID, version); err != nil {
		// systemd-run may time out after the unit was actually started.
		busy, e := c.Launcher.Busy(ctx)
		actual, readErr := readRequest(c.ReceiptPath)
		if busy || readErr == nil && actual.ID == r.ID && actual.Status != "starting" {
			return r, nil
		}
		now := time.Now().UTC()
		r.Status = "failed"
		r.FinishedAt = &now
		r.Error = err.Error()
		return r, errors.Join(err, e, atomicfile.WriteJSON(c.ReceiptPath, r))
	}
	return r, nil
}

// RunWorker is executed in a separate systemd unit so restarting jeehost.service
// cannot kill the updater or its rollback. Tokens never enter the unit arguments.
func RunWorker(ctx context.Context, id, version string) error {
	path := filepath.Join(config.DefaultStateDir, "self-update-worker.json")
	request, err := readRequest(path)
	if err != nil {
		return err
	}
	return runWorker(ctx, path, id, version, func(ctx context.Context, channel Channel) error {
		token, err := ReadTokenFile(TokenPath)
		if err != nil {
			return err
		}
		u := Default(token, channel)
		u.ExpectedVersion = version
		u.Automatic = request.Automatic
		_, err = u.Run(ctx)
		return err
	})
}

func runWorker(ctx context.Context, path, id, version string, work func(context.Context, Channel) error) (err error) {
	if _, err := parseVersion(version); err != nil {
		return errors.New("version du processus de mise à jour invalide")
	}
	r, err := readRequest(path)
	if err != nil {
		return err
	}
	if r.ID != id || r.Version != version || r.Status != "starting" {
		return errors.New("demande de mise à jour absente, obsolète ou déjà traitée")
	}
	r.Status = "running"
	if err := atomicfile.WriteJSON(path, r); err != nil {
		return err
	}
	defer func() {
		now := time.Now().UTC()
		r.FinishedAt = &now
		r.Status = "succeeded"
		if err != nil {
			r.Status = "failed"
			r.Error = err.Error()
		}
		err = errors.Join(err, atomicfile.WriteJSON(path, r))
	}()
	// A CLI action may have acquired the common lock just after launch preflight.
	deadline := time.Now().Add(10 * time.Second)
	for {
		err = work(ctx, r.Channel.normalized())
		if !errors.Is(err, lock.ErrBusy) || time.Now().After(deadline) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
}

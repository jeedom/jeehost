package service

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/jeedom/jeehost/internal/atomicfile"
)

const journalVerbose = "# Géré par Jeehost pendant la journalisation détaillée temporaire.\n[Journal]\nMaxLevelStore=debug\n"

func (s journalState) verboseActive(now time.Time) bool {
	return s.VerboseUntil != nil && s.VerboseUntil.After(now) && s.VerboseUntil.Sub(now) <= time.Hour
}

func (p *JournalPolicy) SetVerbose(ctx context.Context, enabled bool) error {
	return p.change(ctx, func(s *journalState) {
		now := time.Now().UTC()
		if !enabled {
			if s.VerboseUntil != nil {
				s.VerboseUntil = &now
			}
			return
		}
		if !s.verboseActive(now) {
			until := now.Add(time.Hour)
			s.VerboseUntil = &until
		}
	})
}

// Keep the permissive override in /run. A powered-off box always boots with its
// permanent level, then resumes only the remaining part of an unexpired hour.
func (p *JournalPolicy) syncVerboseDropIn(active bool, receipt string) (bool, error) {
	path := filepath.Join(p.runtimeDir, "41-jeehost-verbose.conf")
	info, err := os.Lstat(path)
	if err == nil && info.Mode()&os.ModeSymlink != 0 {
		if active {
			return false, errors.New("la journalisation temporaire est gérée par un lien local")
		}
		return false, nil
	}
	if !active && errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	if active {
		write, err := journalDropInNeedsWrite(path, journalVerbose)
		if err != nil || !write {
			return false, err
		}
	}
	if err := os.Remove(receipt); err != nil && !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	if !active {
		return true, os.Remove(path)
	}
	if err := os.MkdirAll(p.runtimeDir, 0755); err != nil {
		return false, err
	}
	return true, atomicfile.Write(path, []byte(journalVerbose), 0644)
}

// Run sleeps until a change or an expiry. While verbose, periodically recheck
// wall-clock time in case the box synchronizes its clock after boot.
func (p *JournalPolicy) Run(ctx context.Context, observation bool, report func(error)) {
	for ctx.Err() == nil {
		delay, err := p.reconcile(ctx, observation)
		if err != nil && ctx.Err() == nil {
			report(err)
			delay = time.Minute
		}
		var tick <-chan time.Time
		if delay > 0 {
			tick = time.After(delay)
		}
		select {
		case <-ctx.Done():
			return
		case <-p.changed:
		case <-tick:
		}
	}
}

func (p *JournalPolicy) reconcile(ctx context.Context, observation bool) (time.Duration, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	state, err := p.readState()
	if err != nil {
		return 0, err
	}
	p.setEmission(state)
	if observation && state.VerboseUntil == nil {
		return 0, nil
	}
	if state.VerboseUntil != nil && !state.verboseActive(time.Now()) {
		// Remove and reload the runtime override before forgetting the deadline so
		// an interrupted expiry will also be retried in observation mode.
		if err := p.apply(ctx, state, false); err != nil {
			return 0, err
		}
		return 0, p.clearDeadline(state)
	}
	if !observation {
		if err := p.apply(ctx, state, state.VerboseUntil != nil); err != nil {
			return 0, err
		}
	}
	if state.VerboseUntil != nil {
		return min(time.Minute, max(time.Millisecond, time.Until(*state.VerboseUntil))), nil
	}
	return 0, nil
}

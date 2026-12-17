package host

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jeedom/jeehost/internal/atomicfile"
	"github.com/jeedom/jeehost/internal/lock"
	"github.com/jeedom/jeehost/internal/tasks"
)

// RebootSchedule keeps the time in the host's local clock and uses ISO
// weekdays (Monday = 1). Day is zero for a daily schedule.
type RebootSchedule struct {
	Enabled   bool   `json:"enabled"`
	Frequency string `json:"frequency"`
	Day       int    `json:"day"`
	Time      string `json:"time"`
}

func (s RebootSchedule) Validate() error {
	if _, err := time.Parse("15:04", s.Time); err != nil || len(s.Time) != 5 {
		return errors.New("heure attendue au format HH:MM")
	}
	switch s.Frequency {
	case "daily":
		if s.Day != 0 {
			return errors.New("une planification quotidienne ne prend pas de jour")
		}
	case "weekly":
		if s.Day < 1 || s.Day > 7 {
			return errors.New("jour de la semaine attendu entre 1 et 7")
		}
	case "monthly":
		if s.Day < 1 || s.Day > 31 {
			return errors.New("jour du mois attendu entre 1 et 31")
		}
	default:
		return errors.New("fréquence de redémarrage inconnue")
	}
	return nil
}

type rebootScheduleState struct {
	Schema      int            `json:"schema_version"`
	Settings    RebootSchedule `json:"settings"`
	ChangedAt   time.Time      `json:"changed_at"`
	LastAttempt string         `json:"last_attempt,omitempty"`
}

type RebootScheduleStatus struct {
	Settings   RebootSchedule `json:"settings"`
	Timezone   string         `json:"timezone,omitempty"`
	NextAt     *time.Time     `json:"next_at,omitempty"`
	ClockError string         `json:"clock_error,omitempty"`
}

type RebootScheduler struct {
	controller *Controller
	tasks      *tasks.Manager
	path       string
	Blocked    func() bool
}

func NewRebootScheduler(controller *Controller, manager *tasks.Manager) *RebootScheduler {
	return &RebootScheduler{
		controller: controller,
		tasks:      manager,
		path:       filepath.Join(filepath.Dir(manager.Dir), "host-reboot-schedule.json"),
	}
}

func (r *RebootScheduler) load() (rebootScheduleState, error) {
	var state rebootScheduleState
	if err := atomicfile.ReadJSON(r.path, &state); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return rebootScheduleState{Schema: 1, Settings: RebootSchedule{Frequency: "daily", Time: "03:00"}}, nil
		}
		return state, fmt.Errorf("lecture du redémarrage planifié : %w", err)
	}
	if state.Schema != 1 || state.ChangedAt.IsZero() || state.Settings.Validate() != nil {
		return state, errors.New("configuration du redémarrage planifié invalide")
	}
	if state.LastAttempt != "" {
		if _, err := time.Parse(time.DateOnly, state.LastAttempt); err != nil {
			return state, errors.New("date du dernier redémarrage planifié invalide")
		}
	}
	return state, nil
}

func (r *RebootScheduler) location() (*time.Location, string, error) {
	path := filepath.Join(r.controller.Root, "etc/localtime")
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, "", errors.New("fuseau horaire de la box indisponible")
	}
	location, err := time.LoadLocationFromTZData("heure de la box", data)
	if err != nil {
		return nil, "", errors.New("fuseau horaire de la box indisponible")
	}
	if zone := r.controller.systemTimezone(); zone != "" {
		target, _ := os.Readlink(path)
		namedData, _ := os.ReadFile(filepath.Join(r.controller.Root, "usr/share/zoneinfo", zone))
		if strings.HasSuffix(target, "zoneinfo/"+zone) || bytes.Equal(data, namedData) {
			return location, zone, nil
		}
	}
	return location, "", nil
}

func (r *RebootScheduler) Status(preview *RebootSchedule) (RebootScheduleStatus, error) {
	return r.status(preview, false)
}

// Summary skips reading the clock for a disabled schedule in the status poll.
func (r *RebootScheduler) Summary() (RebootScheduleStatus, error) {
	return r.status(nil, true)
}

func (r *RebootScheduler) status(preview *RebootSchedule, omitDisabledClock bool) (RebootScheduleStatus, error) {
	state, err := r.load()
	if err != nil {
		return RebootScheduleStatus{}, err
	}
	now := time.Now()
	if preview != nil && *preview != state.Settings {
		state.Settings = *preview
		state.ChangedAt = now
	}
	result := RebootScheduleStatus{Settings: state.Settings}
	if omitDisabledClock && !state.Settings.Enabled {
		return result, nil
	}
	location, zone, err := r.location()
	if err != nil {
		result.ClockError = err.Error()
		return result, nil
	}
	result.Timezone = zone
	if next := state.next(now, location); !next.IsZero() {
		result.NextAt = &next
	}
	return result, nil
}

func (r *RebootScheduler) Save(ctx context.Context, settings RebootSchedule) error {
	if err := settings.Validate(); err != nil {
		return err
	}
	if err := r.controller.check(); err != nil {
		return err
	}
	_, err := r.tasks.Run(ctx, "host-reboot-schedule-configure", func(_ context.Context, p *tasks.Progress) error {
		state, err := r.load()
		if err != nil || state.Settings == settings {
			return err
		}
		if settings.Enabled {
			if _, _, err := r.location(); err != nil {
				return err
			}
		}
		message := "Désactivation du redémarrage planifié"
		if settings.Enabled {
			message = "Enregistrement du redémarrage planifié"
		}
		if err := p.Step(message); err != nil {
			return err
		}
		state.Settings = settings
		state.ChangedAt = time.Now().UTC()
		return atomicfile.WriteJSON(r.path, state)
	})
	return err
}

func (r *RebootScheduler) Run(ctx context.Context, onError func(error)) {
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	var lastError string
	for {
		err := r.tick(ctx, time.Now)
		if err == nil {
			lastError = ""
		} else if !errors.Is(err, lock.ErrBusy) && ctx.Err() == nil && err.Error() != lastError {
			lastError = err.Error()
			onError(err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (r *RebootScheduler) tick(ctx context.Context, clock func() time.Time) error {
	due := func() (rebootScheduleState, time.Time, error) {
		state, err := r.load()
		if err != nil || !state.Settings.Enabled || ctx.Err() != nil {
			return state, time.Time{}, err
		}
		location, _, err := r.location()
		if err != nil {
			return state, time.Time{}, err
		}
		now := clock()
		next := state.next(now.Truncate(time.Minute).Add(-time.Nanosecond), location)
		if next.After(now) || !next.IsZero() && r.Blocked != nil && r.Blocked() {
			next = time.Time{}
		}
		return state, next, nil
	}

	if _, next, err := due(); err != nil || next.IsZero() {
		return err
	}
	var state rebootScheduleState
	var next time.Time
	condition := func() (bool, error) {
		var err error
		state, next, err = due()
		return !next.IsZero(), err
	}
	_, err := r.tasks.StartWhen(ctx, "host-reboot-scheduled", condition, func(ctx context.Context, p *tasks.Progress) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		// Record the occurrence before asking systemd. A service restart,
		// repeated clock hour or interrupted command cannot resend it.
		state.LastAttempt = next.Format(time.DateOnly)
		if err := atomicfile.WriteJSON(r.path, state); err != nil {
			return err
		}
		return r.tasks.PowerWork("reboot", r.controller.Power)(ctx, p)
	})
	return err
}

func (s rebootScheduleState) next(after time.Time, location *time.Location) time.Time {
	if !s.Settings.Enabled {
		return time.Time{}
	}
	if s.ChangedAt.After(after) {
		after = s.ChangedAt
	}
	year, month, day := after.In(location).Date()
	first := time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
	clock, _ := time.Parse("15:04", s.Settings.Time)
	for offset := 0; offset <= 32; offset++ {
		date := first.AddDate(0, 0, offset)
		if date.Format(time.DateOnly) <= s.LastAttempt || !s.Settings.matchesDate(date) {
			continue
		}
		wall := date.Add(time.Duration(clock.Hour())*time.Hour + time.Duration(clock.Minute())*time.Minute)
		if candidate := localRebootTime(wall, location); candidate.After(after) {
			return candidate
		}
	}
	return time.Time{}
}

func (s RebootSchedule) matchesDate(date time.Time) bool {
	switch s.Frequency {
	case "weekly":
		return (int(date.Weekday())+6)%7+1 == s.Day
	case "monthly":
		lastDay := time.Date(date.Year(), date.Month()+1, 0, 0, 0, 0, 0, time.UTC).Day()
		return date.Day() == min(s.Day, lastDay)
	default:
		return true
	}
}

// Use the first instance of a repeated hour, or the first valid time after a
// forward clock change when the requested time does not exist.
func localRebootTime(wall time.Time, location *time.Location) time.Time {
	localWall := func(t time.Time) time.Time {
		_, offset := t.Zone()
		return t.UTC().Add(time.Duration(offset) * time.Second)
	}
	guess := time.Date(wall.Year(), wall.Month(), wall.Day(), wall.Hour(), wall.Minute(), 0, 0, location)
	start, end := guess.ZoneBounds()
	var result time.Time
	samples := []time.Time{guess, end}
	if !start.IsZero() {
		samples = append(samples, start.Add(-time.Nanosecond))
	}
	for _, sample := range samples {
		if sample.IsZero() {
			continue
		}
		_, offset := sample.In(location).Zone()
		candidate := wall.Add(-time.Duration(offset) * time.Second).In(location)
		if localWall(candidate).Equal(wall) && (result.IsZero() || candidate.Before(result)) {
			result = candidate
		}
	}
	if !result.IsZero() {
		return result
	}
	for _, boundary := range []time.Time{start, end} {
		if !boundary.IsZero() && wall.After(localWall(boundary.Add(-time.Nanosecond))) && wall.Before(localWall(boundary)) {
			return boundary
		}
	}
	return time.Time{}
}

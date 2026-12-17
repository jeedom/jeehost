package deploy

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/jeedom/jeehost/internal/atomicfile"
	"github.com/jeedom/jeehost/internal/docker"
	"github.com/jeedom/jeehost/internal/lock"
	"github.com/jeedom/jeehost/internal/tasks"
)

const imageCheckInterval = 6 * time.Hour

type ImageUpdatePolicy struct {
	Enabled     bool   `json:"enabled"`
	Time        string `json:"time"`
	StableHours int    `json:"stable_hours"`
}

func DefaultImageUpdatePolicy() ImageUpdatePolicy {
	return ImageUpdatePolicy{Time: "03:00", StableHours: 48}
}

func (p ImageUpdatePolicy) Validate() error {
	if _, err := time.Parse("15:04", p.Time); err != nil || len(p.Time) != 5 {
		return errors.New("heure de mise à jour attendue au format HH:MM")
	}
	if p.StableHours < 0 || p.StableHours > 8760 {
		return errors.New("délai de stabilité attendu entre 0 et 8760 heures")
	}
	return nil
}

type imageUpdatePolicies struct {
	SchemaVersion int                          `json:"schema_version"`
	Targets       map[string]ImageUpdatePolicy `json:"targets"`
}

type ImageUpdateCheck struct {
	Name        string                     `json:"name"`
	Identity    string                     `json:"identity"`
	Status      string                     `json:"status"`
	Images      map[string]docker.Manifest `json:"images,omitempty"`
	Fingerprint string                     `json:"fingerprint,omitempty"`
	FirstSeenAt time.Time                  `json:"first_seen_at"`
	CheckedAt   time.Time                  `json:"checked_at"`
	Blocked     string                     `json:"blocked,omitempty"`
	LastAttempt string                     `json:"last_attempt,omitempty"`
	Error       string                     `json:"error,omitempty"`
}

type imageUpdateChecks struct {
	SchemaVersion int                         `json:"schema_version"`
	NextCheckAt   time.Time                   `json:"next_check_at"`
	Targets       map[string]ImageUpdateCheck `json:"targets"`
}

type ImageUpdatesStatus struct {
	CheckIntervalHours int                          `json:"check_interval_hours"`
	Policies           map[string]ImageUpdatePolicy `json:"policies"`
	Targets            map[string]ImageUpdateCheck  `json:"targets"`
	NextCheckAt        time.Time                    `json:"next_check_at"`
	Timezone           string                       `json:"timezone"`
	Error              string                       `json:"error,omitempty"`
}

func (m *Manager) imageUpdatesPath(name string) string {
	return filepath.Join(filepath.Dir(m.StatePath), "container-image-"+name+".json")
}

func (m *Manager) loadImagePolicies() (imageUpdatePolicies, error) {
	s := imageUpdatePolicies{SchemaVersion: 1, Targets: map[string]ImageUpdatePolicy{}}
	err := atomicfile.ReadJSON(m.imageUpdatesPath("policies"), &s)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil || s.SchemaVersion != 1 || s.Targets == nil || len(s.Targets) > 512 {
		return s, errors.New("réglages des mises à jour d’images illisibles ; automatismes suspendus")
	}
	for key, p := range s.Targets {
		if !validImageUpdateKey(key) || p.Validate() != nil {
			return s, errors.New("réglages des mises à jour d’images invalides ; automatismes suspendus")
		}
	}
	return s, nil
}

func (m *Manager) loadImageChecks() (imageUpdateChecks, error) {
	s := imageUpdateChecks{SchemaVersion: 1, Targets: map[string]ImageUpdateCheck{}}
	err := atomicfile.ReadJSON(m.imageUpdatesPath("checks"), &s)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil || s.SchemaVersion != 1 || s.Targets == nil || len(s.Targets) > 512 {
		return s, errors.New("résultats des vérifications d’images illisibles ; automatismes suspendus")
	}
	return s, nil
}

func validImageUpdateKey(key string) bool {
	if key == "jeedom" {
		return true
	}
	if id, ok := strings.CutPrefix(key, "service:"); ok {
		return serviceKey.MatchString(id)
	}
	if name, ok := strings.CutPrefix(key, "docker:"); ok {
		return externalName.MatchString(name)
	}
	if id, ok := strings.CutPrefix(key, "compose:"); ok {
		return projectNamePattern.MatchString(id)
	}
	return false
}

func imageUpdateLocation() *time.Location {
	// Resolve again after an explicit host timezone change, without restarting Jeehost.
	if path, err := filepath.EvalSymlinks("/etc/localtime"); err == nil {
		if _, name, ok := strings.Cut(path, "/zoneinfo/"); ok {
			if location, err := time.LoadLocation(name); err == nil {
				return location
			}
		}
	}
	if data, err := os.ReadFile("/etc/localtime"); err == nil {
		if location, err := time.LoadLocationFromTZData("Hôte", data); err == nil {
			return location
		}
	}
	return time.Local
}

func (m *Manager) ImageUpdatesStatus() ImageUpdatesStatus {
	p, pe := m.loadImagePolicies()
	c, ce := m.loadImageChecks()
	r := ImageUpdatesStatus{CheckIntervalHours: int(imageCheckInterval / time.Hour), Policies: p.Targets, Targets: c.Targets, NextCheckAt: c.NextCheckAt, Timezone: imageUpdateLocation().String()}
	for key, check := range r.Targets {
		if key == "jeedom" || strings.HasPrefix(key, "service:") {
			target, complete := m.managedImageState(key)
			if target.Identity == check.Identity {
				continue
			}
			// Recreating a container invalidates its old identity, not the
			// registry check. A known installed digest can still be current;
			// another selection simply awaits a new check, without an error.
			current := complete && check.Error == "" && len(target.Members) > 0
			for _, member := range target.Members {
				manifest, ok := check.Images[member.Reference]
				// Une première installation épingle l'index multi-architecture ;
				// le même index désigne le même manifeste de plateforme.
				pinned := member.Pinned == Repository(member.Reference)+"@"+manifest.Digest ||
					digestPattern.MatchString(manifest.IndexDigest) && member.Pinned == Repository(member.Reference)+"@"+manifest.IndexDigest
				current = current && ok && digestPattern.MatchString(manifest.Digest) && pinned
			}
			check.Status, check.Error, check.Blocked, check.Fingerprint = "stale", "", "", ""
			check.FirstSeenAt = time.Time{}
			if current {
				check.Status, check.Identity = "current", target.Identity
			} else {
				check.Images = nil
			}
			r.Targets[key] = check
		}
	}
	if err := errors.Join(pe, ce); err != nil {
		r.Error = err.Error()
	}
	return r
}

func (m *Manager) ImageUpdatePolicyWork(key string, policy ImageUpdatePolicy) tasks.Work {
	return m.imageUpdatePolicyWork(key, "", policy)
}

func (m *Manager) ExternalImageUpdatePolicyWork(key, revision string, policy ImageUpdatePolicy) tasks.Work {
	return m.imageUpdatePolicyWork(key, revision, policy)
}

// Called only by task work under the common operation lock.
func (m *Manager) imageUpdatePolicyWork(key, revision string, policy ImageUpdatePolicy) tasks.Work {
	return func(ctx context.Context, p *tasks.Progress) error {
		if m.Reason != "" {
			return errors.New(m.Reason)
		}
		if !validImageUpdateKey(key) || policy.Validate() != nil {
			return errors.New("cible ou réglages de mise à jour invalides")
		}
		targets, err := m.imageUpdateTargets(ctx)
		if err != nil {
			return err
		}
		target, ok := targets[key]
		if !ok {
			return errors.New("service absent ou image non vérifiable")
		}
		if revision != "" && target.Identity != revision {
			return errors.New("déploiement Docker modifié ; actualisez Services")
		}
		s, err := m.loadImagePolicies()
		if err != nil {
			return err
		}
		s.Targets[key] = policy
		if len(s.Targets) > 512 {
			return errors.New("trop de réglages de services")
		}
		if err = atomicfile.WriteJSON(m.imageUpdatesPath("policies"), s); err != nil {
			return err
		}
		return p.Step("Réglages de mise à jour automatique enregistrés")
	}
}

type imageUpdateMember struct {
	Reference, Pinned, ImageID string
}

type imageUpdateTarget struct {
	Name, Identity string
	Members        []imageUpdateMember
	Running        bool
	Error          string
}

func (m *Manager) checkImageTarget(ctx context.Context, key string, target imageUpdateTarget, old ImageUpdateCheck) ImageUpdateCheck {
	now := m.Now()
	r := ImageUpdateCheck{Name: target.Name, Identity: target.Identity, CheckedAt: now, Status: "unknown", Blocked: old.Blocked, LastAttempt: old.LastAttempt}
	if target.Error != "" {
		r.Error = target.Error
		return r
	}
	var e Engine
	var err error
	if key == "jeedom" {
		e, _, err = m.connectEngine(ctx)
	} else if strings.HasPrefix(key, "docker:") || strings.HasPrefix(key, "compose:") {
		e, err = m.externalImageEngine(ctx)
	} else {
		e, err = m.serviceEngine(ctx)
	}
	if err != nil {
		r.Error = err.Error()
		return r
	}
	defer e.Close()
	r.Images = map[string]docker.Manifest{}
	r.Status = "current"
	for _, member := range target.Members {
		manifest, err := e.ResolvePlatform(ctx, member.Reference, m.Arch)
		if err == nil && (!digestPattern.MatchString(manifest.Digest) || !digestPattern.MatchString(manifest.ConfigDigest)) {
			err = errors.New("manifeste distant invalide")
		}
		current := manifest.MatchesImageID(member.ImageID)
		if err == nil && member.Pinned != "" {
			var active docker.Manifest
			active, err = m.activeManifest(ctx, e, member.Pinned, member.ImageID)
			if err == nil && !active.MatchesImageID(member.ImageID) {
				err = errors.New("identité de l’image active incohérente")
			}
			current = active.Digest == manifest.Digest
		}
		if err != nil {
			r.Status, r.Error = "unknown", err.Error()
			return r
		}
		r.Images[member.Reference] = manifest
		if !current {
			r.Status = "available"
		}
	}
	// Platform digests only: another architecture changing in an index must not
	// reset the waiting period or trigger a replacement on this host.
	images := map[string]string{}
	for reference, manifest := range r.Images {
		images[reference] = manifest.Digest
	}
	data, _ := json.Marshal(images)
	r.Fingerprint = fmt.Sprintf("%x", sha256.Sum256(data))
	if r.Status == "available" {
		r.FirstSeenAt = now
		if old.Identity == r.Identity && old.Fingerprint == r.Fingerprint && !old.FirstSeenAt.IsZero() && !old.FirstSeenAt.After(now) {
			r.FirstSeenAt = old.FirstSeenAt
		}
	}
	return r
}

func (m *Manager) ImagesCheckWork() tasks.Work {
	return func(ctx context.Context, p *tasks.Progress) error {
		if m.Reason != "" {
			return errors.New(m.Reason)
		}
		ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
		defer cancel()
		cache, err := m.loadImageChecks()
		if err != nil {
			return err
		}
		// Persist a retry time before network work; an interruption or inventory
		// failure must not create another failed task every minute after reboot.
		cache.NextCheckAt = m.Now().Add(time.Hour)
		if err = atomicfile.WriteJSON(m.imageUpdatesPath("checks"), cache); err != nil {
			return err
		}
		targets, err := m.imageUpdateTargets(ctx)
		if err != nil {
			return err
		}
		for key := range cache.Targets {
			if _, ok := targets[key]; !ok {
				delete(cache.Targets, key)
			}
		}
		keys := make([]string, 0, len(targets))
		for key := range targets {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		var failures []error
		for _, key := range keys {
			if err := ctx.Err(); err != nil {
				return err
			}
			if err = p.Step("Vérification des images : " + targets[key].Name); err != nil {
				return err
			}
			checkCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
			check := m.checkImageTarget(checkCtx, key, targets[key], cache.Targets[key])
			cancel()
			cache.Targets[key] = check
			if check.Error != "" {
				failures = append(failures, fmt.Errorf("%s : %s", check.Name, check.Error))
			}
			if err = atomicfile.WriteJSON(m.imageUpdatesPath("checks"), cache); err != nil {
				return err
			}
		}
		cache.NextCheckAt = m.Now().Add(imageCheckInterval)
		if len(failures) > 0 {
			cache.NextCheckAt = m.Now().Add(time.Hour)
		}
		return errors.Join(errors.Join(failures...), atomicfile.WriteJSON(m.imageUpdatesPath("checks"), cache))
	}
}

func imageUpdateDue(policy ImageUpdatePolicy, check ImageUpdateCheck, now time.Time, location *time.Location) bool {
	if !policy.Enabled || policy.Validate() != nil || check.Status != "available" || check.Error != "" || check.Fingerprint == "" || check.Blocked == check.Fingerprint || check.FirstSeenAt.IsZero() || check.FirstSeenAt.After(now) || now.Sub(check.FirstSeenAt) < time.Duration(policy.StableHours)*time.Hour {
		return false
	}
	local := now.In(location)
	hour, _ := time.Parse("15:04", policy.Time)
	slot := time.Date(local.Year(), local.Month(), local.Day(), hour.Hour(), hour.Minute(), 0, 0, location)
	if slot.Hour() != hour.Hour() || slot.Minute() != hour.Minute() {
		return false // The requested local hour does not exist on a DST change.
	}
	// A short retry window tolerates a busy lock. A missed night never starts
	// an unattended replacement in the middle of the following day.
	return !local.Before(slot) && local.Sub(slot) < 10*time.Minute && check.LastAttempt != local.Format("2006-01-02")
}

func (m *Manager) imagesReady() bool {
	if m.Reason != "" || m.ImageUpdatesReady != nil && !m.ImageUpdatesReady() {
		return false
	}
	s, err := LoadState(m.StatePath)
	if errors.Is(err, os.ErrNotExist) {
		return true
	}
	return err == nil && s.Phase == "ready" && s.ImageChange == nil && s.HostChange == nil && s.Reset == nil && !s.PendingStop && s.Mode != "maintenance"
}

func (m *Manager) automaticImagesWorkAt(key string, scheduled time.Time) tasks.Work {
	return func(ctx context.Context, p *tasks.Progress) error {
		if !m.imagesReady() {
			return errors.New("mise à jour d’image différée pendant une autre maintenance")
		}
		policies, err := m.loadImagePolicies()
		if err != nil {
			return err
		}
		cache, err := m.loadImageChecks()
		if err != nil {
			return err
		}
		policy, old := policies.Targets[key], cache.Targets[key]
		if !imageUpdateDue(policy, old, scheduled, imageUpdateLocation()) {
			return nil
		}
		targets, err := m.imageUpdateTargets(ctx)
		if err != nil {
			return err
		}
		target, ok := targets[key]
		if !ok || !target.Running || target.Identity != old.Identity || target.Error != "" {
			return p.Step("Mise à jour différée : service arrêté, modifié ou en maintenance")
		}
		checkCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
		fresh := m.checkImageTarget(checkCtx, key, target, old)
		cancel()
		cache.Targets[key] = fresh
		if err = atomicfile.WriteJSON(m.imageUpdatesPath("checks"), cache); err != nil {
			return err
		}
		if !imageUpdateDue(policy, fresh, scheduled, imageUpdateLocation()) || !m.imagesReady() {
			return p.Step("Mise à jour différée : image nouvelle, indisponible ou délai de stabilité non atteint")
		}
		// Block before any pull/mutation. A failure or process interruption must
		// not repeatedly replace a broken image every night.
		fresh.Blocked = fresh.Fingerprint
		fresh.LastAttempt = scheduled.In(imageUpdateLocation()).Format("2006-01-02")
		cache.Targets[key] = fresh
		if err = atomicfile.WriteJSON(m.imageUpdatesPath("checks"), cache); err != nil {
			return err
		}
		copy := *m
		copy.automaticImages = fresh.Images
		work, err := copy.imageUpdateWork(ctx, key, target)
		if err == nil {
			err = work(ctx, p)
		}
		if err != nil {
			fresh.Error = "Échec de la mise à jour automatique ; intervention manuelle nécessaire"
		} else {
			fresh.Status, fresh.Blocked, fresh.Error = "current", "", ""
			fresh.FirstSeenAt = time.Time{}
			fresh.CheckedAt = m.Now()
			if key == "jeedom" || strings.HasPrefix(key, "service:") {
				fresh.Identity = m.managedImageIdentity(key)
			} else if targets, readErr := m.imageUpdateTargets(ctx); readErr == nil {
				fresh.Identity = targets[key].Identity
			}
		}
		cache.Targets[key] = fresh
		return errors.Join(err, atomicfile.WriteJSON(m.imageUpdatesPath("checks"), cache))
	}
}

// Freeze exactly the platform manifests that have passed the waiting period.
// The tag can move while layers download; the replacement still uses this digest.
func (m *Manager) resolveUpdateImage(ctx context.Context, e Engine, reference string) (docker.Manifest, error) {
	if m.automaticImages != nil {
		manifest, ok := m.automaticImages[reference]
		if !ok {
			return docker.Manifest{}, errors.New("image hors de la sélection automatique vérifiée")
		}
		return manifest, nil
	}
	return e.ResolvePlatform(ctx, reference, m.Arch)
}

func (m *Manager) RunImageUpdates(ctx context.Context, report func(error)) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		if err := m.tickImageUpdates(ctx); err != nil && !errors.Is(err, lock.ErrBusy) && report != nil {
			report(err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (m *Manager) tickImageUpdates(ctx context.Context) error {
	if !m.imagesReady() || ctx.Err() != nil {
		return nil
	}
	cache, err := m.loadImageChecks()
	if err != nil {
		return err
	}
	if cache.NextCheckAt.IsZero() || !m.Now().Before(cache.NextCheckAt) || cache.NextCheckAt.After(m.Now().Add(imageCheckInterval)) {
		_, err = m.Tasks.StartWhen(ctx, "images-check", func() (bool, error) {
			current, err := m.loadImageChecks()
			return m.imagesReady() && (current.NextCheckAt.IsZero() || !m.Now().Before(current.NextCheckAt) || current.NextCheckAt.After(m.Now().Add(imageCheckInterval))), err
		}, m.ImagesCheckWork())
		return err
	}
	policies, err := m.loadImagePolicies()
	if err != nil {
		return err
	}
	keys := make([]string, 0, len(policies.Targets))
	for key := range policies.Targets {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	now := m.Now()
	var due []string
	for _, key := range keys {
		if !imageUpdateDue(policies.Targets[key], cache.Targets[key], now, imageUpdateLocation()) {
			continue
		}
		due = append(due, key)
	}
	if len(due) == 0 {
		return nil
	}
	// Read identities/running state under a shared lock, then revalidate in
	// work under the task's exclusive lock. Stopped/changed targets never
	// generate a task and cannot starve other services scheduled at this time.
	l, err := lock.AcquireRead(m.Tasks.LockPath)
	if err != nil {
		return err
	}
	targets, err := m.imageUpdateTargets(ctx)
	l.Close()
	if err != nil {
		return err
	}
	due = slices.DeleteFunc(due, func(key string) bool {
		t, ok := targets[key]
		return !ok || !t.Running || t.Error != "" || t.Identity != cache.Targets[key].Identity
	})
	if len(due) == 0 {
		return nil
	}
	_, err = m.Tasks.Start(ctx, "images-auto-update", func(ctx context.Context, p *tasks.Progress) error {
		var failures []error
		for _, key := range due {
			if err := ctx.Err(); err != nil {
				return errors.Join(append(failures, err)...)
			}
			if err := m.automaticImagesWorkAt(key, now)(ctx, p); err != nil {
				failures = append(failures, err)
			}
		}
		return errors.Join(failures...)
	})
	return err
}

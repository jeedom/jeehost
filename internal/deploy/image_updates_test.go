package deploy

import (
	"context"
	"encoding/json"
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

func imageChecksTask(t *testing.T, m *Manager) imageUpdateChecks {
	t.Helper()
	if _, err := m.Tasks.Run(context.Background(), "images-check", m.ImagesCheckWork()); err != nil {
		t.Fatal(err)
	}
	s, err := m.loadImageChecks()
	if err != nil {
		t.Fatal(err)
	}
	return s
}
func automaticPolicy(t *testing.T, m *Manager, key string, now time.Time) {
	t.Helper()
	p := DefaultImageUpdatePolicy()
	p.Enabled = true
	p.Time = now.In(imageUpdateLocation()).Format("15:04")
	if _, err := m.Tasks.Run(context.Background(), "images-settings", m.ImageUpdatePolicyWork(key, p)); err != nil {
		t.Fatal(err)
	}
}
func TestContainerImagesWaitForSamePlatformAndRespectTimezone(t *testing.T) {
	location, err := time.LoadLocation("Europe/Paris")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 10, 29, 2, 0, 0, 0, time.UTC) // 03:00 in Paris
	p := ImageUpdatePolicy{true, "03:00", 48}
	c := ImageUpdateCheck{Status: "available", Fingerprint: strings.Repeat("a", 64), FirstSeenAt: now.Add(-48 * time.Hour)}
	if !imageUpdateDue(p, c, now, location) {
		t.Fatal("48h boundary/timezone missed")
	}
	for _, name := range []string{"too-young", "before-hour", "missed-window", "blocked", "unknown", "future", "already-today", "disabled"} {
		t.Run(name, func(t *testing.T) {
			policy, check, at := p, c, now
			switch name {
			case "too-young":
				check.FirstSeenAt = now.Add(-48*time.Hour + time.Nanosecond)
			case "before-hour":
				at = now.Add(-time.Minute)
			case "missed-window":
				at = now.Add(10 * time.Minute)
			case "blocked":
				check.Blocked = check.Fingerprint
			case "unknown":
				check.Status = "unknown"
			case "future":
				check.FirstSeenAt = now.Add(time.Hour)
			case "already-today":
				check.LastAttempt = "2026-10-29"
			case "disabled":
				policy.Enabled = false
			}
			if imageUpdateDue(policy, check, at, location) {
				t.Fatal("unsafe scheduled update")
			}
		})
	}
}
func TestContainerImagesCheckIsReadOnlyAndSurvivesRestart(t *testing.T) {
	m, f := fixture(t)
	run(t, m)
	newRemote(f)
	now := time.Now().UTC()
	m.Now = func() time.Time { return now }
	cache := imageChecksTask(t, m)
	c := cache.Targets["jeedom"]
	if c.Status != "available" || !c.FirstSeenAt.Equal(now) || f.pulls != 1 || f.stops != 0 {
		t.Fatal(c, f.pulls, f.stops)
	}
	now = now.Add(24 * time.Hour)
	cache = imageChecksTask(t, m)
	if !cache.Targets["jeedom"].FirstSeenAt.Equal(c.FirstSeenAt) {
		t.Fatal("lost first observation")
	}
	// A fresh Manager reads the persisted deadline and policy; no boot-specific reset.
	copy := *m
	before := f.platformCalls
	if err := copy.tickImageUpdates(context.Background()); err != nil {
		t.Fatal(err)
	}
	m.Tasks.Wait()
	if f.platformCalls != before {
		t.Fatal("checked again before persisted deadline")
	}
	f.nextDigest = "sha256:" + strings.Repeat("9", 64)
	cache = imageChecksTask(t, m)
	if !cache.Targets["jeedom"].FirstSeenAt.Equal(now) {
		t.Fatal("tag movement did not restart waiting period")
	}
}
func TestAutomaticJeedomImageIsDirectAndUsesWaitedDigest(t *testing.T) {
	m, f := fixture(t)
	run(t, m)
	newRemote(f)
	now := time.Now().UTC()
	m.Now = func() time.Time { return now }
	imageChecksTask(t, m)
	now = now.Add(48 * time.Hour)
	automaticPolicy(t, m, "jeedom", now)
	before, _ := LoadState(m.StatePath)
	if _, err := m.Tasks.Run(context.Background(), "images-auto-update", m.automaticImagesWorkAt("jeedom", m.Now())); err != nil {
		t.Fatal(err)
	}
	after, err := LoadState(m.StatePath)
	if err != nil || after.PinnedImage != Repository(DefaultImage)+"@"+f.nextDigest || after.ID != before.ID || after.ImageChange != nil || f.stops != 1 || len(f.volumeRemoves) > 0 {
		t.Fatal(after, err)
	}
	// fakeEngine has no ExecMaintenance: success proves no backup/restore was attempted.
	c := m.ImageUpdatesStatus().Targets["jeedom"]
	if c.Status != "current" || c.Blocked != "" {
		t.Fatal(c)
	}
	if entries, _ := os.ReadDir(filepath.Join(filepath.Dir(m.StatePath), "image-backups")); len(entries) > 0 {
		t.Fatal("automatic update made a backup")
	}
}
func TestAutomaticImagesRejectMovedTagStoppedAndFailedVersion(t *testing.T) {
	for _, name := range []string{"moved-tag", "stopped", "maintenance", "worker", "failed"} {
		t.Run(name, func(t *testing.T) {
			m, f := fixture(t)
			run(t, m)
			newRemote(f)
			now := time.Now().UTC()
			m.Now = func() time.Time { return now }
			imageChecksTask(t, m)
			now = now.Add(48 * time.Hour)
			automaticPolicy(t, m, "jeedom", now)
			switch name {
			case "moved-tag":
				f.nextDigest = "sha256:" + strings.Repeat("c", 64)
			case "stopped":
				s, _ := LoadState(m.StatePath)
				s.Desired = "stopped"
				_ = SaveState(m.StatePath, s)
				f.container.State.Running = false
			case "maintenance":
				s, _ := LoadState(m.StatePath)
				s.Mode = "maintenance"
				_ = SaveState(m.StatePath, s)
			case "worker":
				m.ImageUpdatesReady = func() bool { return false }
			case "failed":
				f.pullErr = errors.New("download failed")
			}
			_, err := m.Tasks.Run(context.Background(), "images-auto-update", m.automaticImagesWorkAt("jeedom", m.Now()))
			if (name == "worker" || name == "maintenance" || name == "failed") != (err != nil) {
				t.Fatal(name, err)
			}
			if f.stops != 0 || (name != "failed" && f.pulls != 1) {
				t.Fatal("changed Docker", f.stops, f.pulls)
			}
			if name == "failed" {
				c := m.ImageUpdatesStatus().Targets["jeedom"]
				if c.Blocked == "" || c.Blocked != c.Fingerprint {
					t.Fatal("failed version not blocked", c)
				}
				f.pullErr = nil
				now = now.Add(24 * time.Hour)
				imageChecksTask(t, m)
				pulls := f.pulls
				if _, err = m.Tasks.Run(context.Background(), "images-auto-update", m.automaticImagesWorkAt("jeedom", m.Now())); err != nil || pulls != f.pulls {
					t.Fatal("retried blocked version", err)
				}
			}
		})
	}
}
func TestContainerImageSchedulerDoesNotTaskStoppedService(t *testing.T) {
	m, f := fixture(t)
	run(t, m)
	newRemote(f)
	now := time.Now().UTC()
	m.Now = func() time.Time { return now }
	imageChecksTask(t, m)
	now = now.Add(48 * time.Hour)
	imageChecksTask(t, m)
	automaticPolicy(t, m, "jeedom", now)
	f.container.State.Running = false
	before, _ := m.Tasks.List()
	if err := m.tickImageUpdates(context.Background()); err != nil {
		t.Fatal(err)
	}
	m.Tasks.Wait()
	after, _ := m.Tasks.List()
	if len(before) != len(after) {
		t.Fatal("stopped service generated a task")
	}
	l, err := lock.Acquire(m.Tasks.LockPath)
	if err != nil {
		t.Fatal(err)
	}
	if err = m.tickImageUpdates(context.Background()); !errors.Is(err, lock.ErrBusy) {
		t.Fatal(err)
	}
	l.Close()
}
func TestContainerImagePoliciesFailClosedAndRemainIndependent(t *testing.T) {
	m, e, d := catalogFixture(t)
	if err := runCatalog(m, d, "install", ServiceRequest{}); err != nil {
		t.Fatal(err)
	}
	cache := imageChecksTask(t, m)
	if len(cache.Targets) != 1 || cache.Targets["service:stack"].Status != "current" {
		t.Fatal(cache)
	}
	now := time.Now().UTC()
	automaticPolicy(t, m, "service:stack", now)
	p, err := m.loadImagePolicies()
	if err != nil || !p.Targets["service:stack"].Enabled || p.Targets["jeedom"].Enabled {
		t.Fatal(p, err)
	}
	if e.stops != 0 {
		t.Fatal("settings changed Docker")
	}
	if err = os.WriteFile(m.imageUpdatesPath("policies"), []byte(`{"schema_version":2,"targets":{}}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = m.loadImagePolicies(); err == nil {
		t.Fatal("unknown schema enabled automatic updates")
	}
	if m.ImageUpdatesStatus().Error == "" {
		t.Fatal("policy failure invisible")
	}
}
func TestExternalImagePolicyChecksDeploymentRevisionBeforeSaving(t *testing.T) {
	c := existingContainer("a", "redis")
	m, _ := externalManager(t, c)
	key := "docker:redis"
	policy := ImageUpdatePolicy{Enabled: true, Time: "04:30", StableHours: 72}
	if _, err := m.Tasks.Run(context.Background(), "images-settings", m.ExternalImageUpdatePolicyWork(key, strings.Repeat("b", 64), policy)); err == nil {
		t.Fatal("stale Docker revision accepted")
	}
	if _, ok := m.ImageUpdatesStatus().Policies[key]; ok {
		t.Fatal("stale Docker policy saved")
	}
	if _, err := m.Tasks.Run(context.Background(), "images-settings", m.ExternalImageUpdatePolicyWork(key, externalRevision([]docker.Container{c}), policy)); err != nil {
		t.Fatal(err)
	}
	if got := m.ImageUpdatesStatus().Policies[key]; got != policy {
		t.Fatal(got)
	}
}

func TestContainerImageComposeOverrideStaysReusable(t *testing.T) {
	c := existingContainer("a", "redis")
	markCompose(t, &c, "test", "redis")
	m, e := externalManager(t, c)
	manifest := docker.Manifest{Digest: "sha256:" + strings.Repeat("b", 64), ConfigDigest: "sha256:" + strings.Repeat("c", 64)}
	m.automaticImages = map[string]docker.Manifest{"docker.io/library/redis:7": manifest}
	var bases [][]string
	m.ComposeRun = func(_ context.Context, _ string, args ...string) ([]byte, error) {
		bases = append(bases, append([]string(nil), args...))
		if strings.Contains(strings.Join(args, " "), "config --format json") {
			return []byte(`{"services":{"redis":{"image":"redis:7"}}}`), nil
		}
		if strings.Contains(strings.Join(args, " "), "up --detach") {
			return nil, errors.New("stop after verifying override")
		}
		return nil, nil
	}
	for pass := 0; pass < 2; pass++ {
		_, err := m.Tasks.Run(context.Background(), "docker-update", m.ExternalWork("update", ExternalRequest{Target: c.ID, Revision: externalRevision([]docker.Container{c}), Confirm: true}))
		if err == nil {
			t.Fatal("fixture failure absent")
		}
		path := m.composeImageOverridePath("test")
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal("override not durable", err)
		}
		var config struct {
			Services map[string]struct {
				Image  string
				Labels map[string]string
			}
		}
		if json.Unmarshal(data, &config) != nil || config.Services["redis"].Image != "docker.io/library/redis@"+manifest.Digest || config.Services["redis"].Labels["io.jeehost.image-reference"] != "docker.io/library/redis:7" {
			t.Fatal(string(data))
		}
		// Simulate Compose-created metadata on the next attempt. Its original tag
		// remains tracked; the persisted override is removed from the config read.
		c.Config.Labels["io.jeehost.image-reference"] = "docker.io/library/redis:7"
		c.Config.Labels["com.docker.compose.project.config_files"] += "," + path
		e.containers[c.ID] = c
	}
	for _, args := range bases {
		joined := strings.Join(args, " ")
		if strings.Contains(joined, "config --format json") && strings.Contains(joined, "compose-image-overrides") {
			t.Fatal("read pinned override instead of original tag", args)
		}
	}
}
func TestContainerImageCheckCacheNeverLeaksServiceSecrets(t *testing.T) {
	m, _, d := catalogFixture(t)
	d.Parameters = append(d.Parameters, ServiceParameter{ID: "password", Label: "Password", Type: "secret", Required: true})
	if err := runCatalog(m, d, "install", ServiceRequest{Parameters: map[string]string{"password": "hidden-container-password"}}); err != nil {
		t.Fatal(err)
	}
	imageChecksTask(t, m)
	data, err := os.ReadFile(m.imageUpdatesPath("checks"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "hidden-container-password") {
		t.Fatal("secret in image cache")
	}
	if err = atomicfile.WriteJSON(m.imageUpdatesPath("checks"), imageUpdateChecks{SchemaVersion: 2}); err != nil {
		t.Fatal(err)
	}
	if err = m.tickImageUpdates(context.Background()); err == nil {
		t.Fatal("invalid check schema accepted")
	}
}

type waitedCatalogEngine struct{ *catalogEngine }

func (e *waitedCatalogEngine) ResolvePlatform(ctx context.Context, ref, arch string) (docker.Manifest, error) {
	if !strings.Contains(ref, "@") && e.next {
		return docker.Manifest{Digest: e.nextDigest, ConfigDigest: e.nextImageID}, nil
	}
	return e.fakeEngine.ResolvePlatform(ctx, ref, arch)
}
func TestAutomaticMultiContainerServiceReplacesOnlyWaitedImages(t *testing.T) {
	m, e, d := catalogFixture(t)
	wrapped := &waitedCatalogEngine{e}
	m.Engine = func() (Engine, error) { return wrapped, nil }
	if err := runCatalog(m, d, "install", ServiceRequest{}); err != nil {
		t.Fatal(err)
	}
	e.next = true
	now := time.Now().UTC()
	m.Now = func() time.Time { return now }
	cache := imageChecksTask(t, m)
	if cache.Targets["service:stack"].Status != "available" || len(cache.Targets["service:stack"].Images) != 2 {
		t.Fatal(cache)
	}
	now = now.Add(48 * time.Hour)
	automaticPolicy(t, m, "service:stack", now)
	if _, err := m.Tasks.Run(context.Background(), "images-auto-update", m.automaticImagesWorkAt("service:stack", m.Now())); err != nil {
		t.Fatal(err)
	}
	s, err := m.loadServiceState("stack")
	if err != nil || s.Pending != nil {
		t.Fatal(s, err)
	}
	for _, member := range s.Current.Members {
		if !strings.HasSuffix(member.PinnedImage, "@"+e.nextDigest) {
			t.Fatal("unwaited target", member)
		}
	}
	if e.stops != 2 || m.ImageUpdatesStatus().Targets["service:stack"].Status != "current" {
		t.Fatal(e.stops)
	}
}

type movingImageEngine struct {
	*fakeEngine
	tagCalls        int
	pulledReference string
}

func (e *movingImageEngine) ResolvePlatform(ctx context.Context, ref, arch string) (docker.Manifest, error) {
	if ref == DefaultImage {
		e.tagCalls++
		if e.tagCalls > 1 {
			return docker.Manifest{Digest: "sha256:" + strings.Repeat("9", 64), ConfigDigest: "sha256:" + strings.Repeat("8", 64)}, nil
		}
	}
	return e.fakeEngine.ResolvePlatform(ctx, ref, arch)
}
func (e *movingImageEngine) Pull(ctx context.Context, ref, arch string, p func(string) error) error {
	e.pulledReference = ref
	return e.fakeEngine.Pull(ctx, ref, arch, p)
}
func TestAutomaticImageTagMovingDuringPullKeepsExactWaitedDigest(t *testing.T) {
	m, f := fixture(t)
	run(t, m)
	newRemote(f)
	now := time.Now().UTC()
	m.Now = func() time.Time { return now }
	imageChecksTask(t, m)
	now = now.Add(48 * time.Hour)
	automaticPolicy(t, m, "jeedom", now)
	engine := &movingImageEngine{fakeEngine: f}
	m.Engine = func() (Engine, error) { return engine, nil }
	if _, err := m.Tasks.Run(context.Background(), "images-auto-update", m.automaticImagesWorkAt("jeedom", m.Now())); err != nil {
		t.Fatal(err)
	}
	if engine.tagCalls != 1 || engine.pulledReference != Repository(DefaultImage)+"@"+f.nextDigest {
		t.Fatal("moving tag was resolved twice", engine.tagCalls, engine.pulledReference)
	}
}

func TestImageCheckAfterManualJeedomUpdateHasNoFalseError(t *testing.T) {
	for _, different := range []bool{false, true} {
		name := "checked image"
		if different {
			name = "another image"
		}
		t.Run(name, func(t *testing.T) {
			m, f := fixture(t)
			run(t, m)
			newRemote(f)
			before := imageChecksTask(t, m).Targets["jeedom"]
			if different {
				f.nextDigest = "sha256:" + strings.Repeat("9", 64)
			}
			if err := imageTask(m, false); err != nil {
				t.Fatal(err)
			}
			calls := f.platformCalls
			check := m.ImageUpdatesStatus().Targets["jeedom"]
			want := "current"
			if different {
				want = "stale"
			}
			if check.Status != want || check.Error != "" || check.Blocked != "" || !check.FirstSeenAt.IsZero() {
				t.Fatal(check)
			}
			if !different && check.Identity != m.managedImageIdentity("jeedom") {
				t.Fatal("known installed image not reconciled", check)
			}
			if f.platformCalls != calls {
				t.Fatal("status polling queried registry")
			}
			cache, err := m.loadImageChecks()
			if err != nil || cache.Targets["jeedom"].Identity != before.Identity {
				t.Fatal("status read changed scheduler cache", cache, err)
			}
		})
	}
}

func TestImageCheckAfterManualServiceUpdateHasNoFalseError(t *testing.T) {
	m, e, d := catalogFixture(t)
	wrapped := &waitedCatalogEngine{e}
	m.Engine = func() (Engine, error) { return wrapped, nil }
	if err := runCatalog(m, d, "install", ServiceRequest{}); err != nil {
		t.Fatal(err)
	}
	e.next = true
	imageChecksTask(t, m)
	if err := runCatalog(m, d, "update", ServiceRequest{}); err != nil {
		t.Fatal(err)
	}
	check := m.ImageUpdatesStatus().Targets["service:stack"]
	if check.Status != "current" || check.Error != "" || check.Identity != m.managedImageIdentity("service:stack") {
		t.Fatal(check)
	}
}

func TestImageCheckStillShowsActualRegistryFailure(t *testing.T) {
	m, f := fixture(t)
	run(t, m)
	f.resolveErr = errors.New("registry offline")
	if _, err := m.Tasks.Run(context.Background(), "images-check", m.ImagesCheckWork()); err == nil {
		t.Fatal("registry failure not exercised")
	}
	check := m.ImageUpdatesStatus().Targets["jeedom"]
	if check.Status != "unknown" || check.Error == "" {
		t.Fatal("actual registry failure was hidden", check)
	}
}

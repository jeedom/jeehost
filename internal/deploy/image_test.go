package deploy

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/jeedom/jeehost/internal/atomicfile"
	"github.com/jeedom/jeehost/internal/docker"
	"github.com/jeedom/jeehost/internal/lock"
)

func imageTask(m *Manager, force bool) error {
	_, err := m.Tasks.Run(context.Background(), "image-update", m.replaceImageWork(replacementOptions{force: force}))
	return err
}
func newRemote(f *fakeEngine) {
	f.nextDigest = "sha256:" + strings.Repeat("e", 64)
	f.nextImageID = "sha256:" + strings.Repeat("f", 64)
}

func TestImageMaintenanceSupportsClassicAndContainerdImageIDs(t *testing.T) {
	for _, store := range []string{"config", "manifest", "index"} {
		t.Run(store, func(t *testing.T) {
			m, f := fixture(t)
			f.imageStore = store
			run(t, m)
			before, err := LoadState(m.StatePath)
			if err != nil {
				t.Fatal(err)
			}
			for _, want := range []string{"current", "available"} {
				if want == "available" {
					newRemote(f)
				}
				if _, err = m.Tasks.Run(context.Background(), "image-check", m.ImageCheckWork()); err != nil {
					t.Fatal(err)
				}
				if status := m.ImageStatus(); status == nil || status.Status != want || status.Active != Repository(DefaultImage)+"@sha256:"+strings.Repeat("d", 64) {
					t.Fatal("platform comparison failed", status)
				}
			}
			afterCheck, _ := LoadState(m.StatePath)
			if !reflect.DeepEqual(before, afterCheck) || f.stops != 0 || f.pulls != 1 {
				t.Fatal("check changed the installation")
			}
			if err = imageTask(m, false); err != nil {
				t.Fatal(err)
			}
			after, err := LoadState(m.StatePath)
			if err != nil || after.ImageChange != nil || after.ImageID != f.localImageID(after.PinnedImage) || after.ImageID != f.container.Image || f.creates != 2 || !f.container.State.Running {
				t.Fatal("Docker image identity was not preserved", after, err)
			}
			if _, err = m.Tasks.Run(context.Background(), "image-check", m.ImageCheckWork()); err != nil || m.ImageStatus().Status != "current" {
				t.Fatal("replacement was not recognized", m.ImageStatus(), err)
			}
			if err = imageTask(m, false); err != nil || f.creates != 2 {
				t.Fatal("unchanged image was recreated", err)
			}
			if err = imageTask(m, true); err != nil || f.creates != 3 || !f.container.State.Running {
				t.Fatal("forced recreation rejected a valid image", err)
			}
		})
	}
}

func TestImageMaintenanceStillRejectsAnUnrelatedImageID(t *testing.T) {
	for _, operation := range []string{"image-check", "image-update"} {
		t.Run(operation, func(t *testing.T) {
			m, f := fixture(t)
			run(t, m)
			s, _ := LoadState(m.StatePath)
			s.ImageID = "sha256:" + strings.Repeat("9", 64)
			f.container.Image = s.ImageID
			if err := SaveState(m.StatePath, s); err != nil {
				t.Fatal(err)
			}
			work := m.ImageCheckWork()
			if operation == "image-update" {
				work = m.replaceImageWork(replacementOptions{})
			}
			if _, err := m.Tasks.Run(context.Background(), operation, work); err == nil {
				t.Fatal("unrelated image accepted")
			}
			if f.stops != 0 || f.removes != 0 || f.pulls != 1 {
				t.Fatal("identity failure changed Docker")
			}
		})
	}
}
func TestImageCheckComparesPlatformNotIndexOrLocalImage(t *testing.T) {
	m, f := fixture(t)
	run(t, m)
	for _, scenario := range []string{"same", "new", "offline"} {
		if scenario == "new" {
			newRemote(f)
		}
		if scenario == "offline" {
			f.resolveErr = errors.New("registry offline")
		}
		_, err := m.Tasks.Run(context.Background(), "image-check", m.ImageCheckWork())
		r := m.ImageStatus()
		if r == nil {
			t.Fatal("no durable result")
		}
		want := map[string]string{"same": "current", "new": "available", "offline": "unknown"}[scenario]
		if r.Status != want || (scenario == "offline") != (err != nil) {
			t.Fatal(scenario, r, err)
		}
		if scenario == "same" && (r.Active == testDigest || r.Active == testImageID || !strings.HasSuffix(r.Active, strings.Repeat("d", 64))) {
			t.Fatal("mixed digest kinds", r)
		}
	}
	if f.stops != 0 || f.removes != 0 || f.pulls != 1 {
		t.Fatal("check mutated Docker")
	}
}
func TestImageUpdateDownloadsBeforeStoppingAndPreservesResources(t *testing.T) {
	m, f := fixture(t)
	run(t, m)
	newRemote(f)
	before, _ := LoadState(m.StatePath)
	volumes := map[string]docker.Volume{}
	for k, v := range f.volumes {
		volumes[k] = v
	}
	f.pullErr = errors.New("failed download")
	if err := imageTask(m, false); err == nil {
		t.Fatal("pull error hidden")
	}
	after, _ := LoadState(m.StatePath)
	if !reflect.DeepEqual(before, after) || !f.container.State.Running || f.stops != 0 || f.removes != 0 {
		t.Fatal("failed pull interrupted deployment")
	}
	f.pullErr = nil
	if err := imageTask(m, false); err != nil {
		t.Fatal(err)
	}
	after, err := LoadState(m.StatePath)
	if err != nil || after.ImageChange != nil || after.Mode != before.Mode || after.Desired != before.Desired || after.ImageID != f.nextImageID || after.ContainerID == before.ContainerID || after.PinnedImage != Repository(DefaultImage)+"@"+f.nextDigest {
		t.Fatal(after, err)
	}
	if !reflect.DeepEqual(volumes, f.volumes) || f.removes != 1 || f.creates != 2 || f.stops != 1 || !f.container.State.Running {
		t.Fatal("storage or lifecycle changed", f)
	}
	if err = m.validateContainer(*f.container, after); err != nil {
		t.Fatal(err)
	}
}
func TestImageForceAndStoppedModes(t *testing.T) {
	for _, mode := range []string{"auto", "manual", "maintenance"} {
		t.Run(mode, func(t *testing.T) {
			m, f := fixture(t)
			run(t, m)
			if err := imageTask(m, false); err != nil {
				t.Fatal(err)
			}
			if f.creates != 1 || f.stops != 0 {
				t.Fatal("same digest recreated without force")
			}
			s, _ := LoadState(m.StatePath)
			s.Mode = mode
			s.Desired = "stopped"
			f.container.State.Running = false
			f.container.State.Status = "exited"
			if err := SaveState(m.StatePath, s); err != nil {
				t.Fatal(err)
			}
			if err := imageTask(m, true); err != nil {
				t.Fatal(err)
			}
			after, _ := LoadState(m.StatePath)
			if after.Mode != mode || after.Desired != "stopped" || f.starts != 1 || f.container.State.Running || f.creates != 2 {
				t.Fatal("voluntary stop ignored", after)
			}
		})
	}
}
func TestFailedReplacementNeverDowngradesAndResumesSameTarget(t *testing.T) {
	m, f := fixture(t)
	run(t, m)
	newRemote(f)
	old, _ := LoadState(m.StatePath)
	f.startErr = errors.New("new image failed")
	if err := imageTask(m, false); err == nil {
		t.Fatal("failure hidden")
	}
	s, err := LoadState(m.StatePath)
	if err != nil || s.Mode != "maintenance" || s.ImageChange == nil || s.PinnedImage != old.PinnedImage || f.container.Image != f.nextImageID || f.creates != 2 {
		t.Fatal(s, err)
	}
	if _, err = m.Action(context.Background(), "start", ""); err == nil {
		t.Fatal("action allowed during pending migration")
	}
	if err = m.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	m.Tasks.Wait()
	if f.creates != 2 || f.removes != 1 {
		t.Fatal("automatic rollback")
	}
	report := m.Observe(context.Background())
	if report.State.PinnedImage != old.PinnedImage || report.ContainerStatus == "conflict" {
		t.Fatal("pending digest reported as committed", report)
	}
	// Registry can disappear or the mutable tag can move: resume uses local plan.
	f.resolveErr = errors.New("registry offline")
	f.startErr = nil
	if err = imageTask(m, false); err != nil {
		t.Fatal(err)
	}
	s, err = LoadState(m.StatePath)
	if err != nil || s.ImageChange != nil || s.ImageID != f.nextImageID || f.creates != 2 || s.Mode != "auto" {
		t.Fatal(s, err)
	}
}
func TestImageResumeAfterRemoveAndCreate(t *testing.T) {
	for _, phase := range []string{"remove", "create"} {
		t.Run(phase, func(t *testing.T) {
			m, f := fixture(t)
			run(t, m)
			newRemote(f)
			if phase == "remove" {
				f.afterRemove = func() { f.createErr = errors.New("interrupted before create") }
			} else {
				f.createAfter = func() { f.inspectErr = errors.New("interrupted after create") }
			}
			if err := imageTask(m, false); err == nil {
				t.Fatal("failure hidden")
			}
			f.createErr = nil
			f.inspectErr = nil
			f.afterRemove = nil
			f.createAfter = nil
			f.resolveErr = errors.New("offline")
			if err := imageTask(m, false); err != nil {
				t.Fatal(err)
			}
			if f.creates != 2 || f.removes != 1 || len(f.volumes) != 2 {
				t.Fatal("duplicate replacement", f)
			}
		})
	}
}
func TestImageReplacementRejectsForeignOrMissingResources(t *testing.T) {
	for _, scenario := range []string{"foreign", "volume", "lock", "invalid-image", "stop"} {
		t.Run(scenario, func(t *testing.T) {
			m, f := fixture(t)
			run(t, m)
			newRemote(f)
			switch scenario {
			case "foreign":
				f.container.Config.Labels = map[string]string{}
			case "volume":
				delete(f.volumes, HTMLVolume)
			case "lock":
				l, err := lock.Acquire(m.Tasks.LockPath)
				if err != nil {
					t.Fatal(err)
				}
				defer l.Close()
			case "invalid-image":
				f.badHealth = true
			case "stop":
				f.stopErr = errors.New("stop refused")
			}
			if err := imageTask(m, false); err == nil {
				t.Fatal("unsafe replacement accepted")
			}
			if f.removes != 0 || f.creates != 1 {
				t.Fatal("mutated protected resource")
			}
		})
	}
}

func TestHealthFailureAfterNewImageStartedNeverRestoresOldMariaDB(t *testing.T) {
	m, f := fixture(t)
	run(t, m)
	newRemote(f)
	before, _ := LoadState(m.StatePath)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	f.unhealthy = true
	f.startAfter = cancel
	if _, err := m.Tasks.Run(ctx, "image-update", m.replaceImageWork(replacementOptions{})); err == nil {
		t.Fatal("unhealthy image accepted")
	}
	after, err := LoadState(m.StatePath)
	if err != nil || after.PinnedImage != before.PinnedImage || after.ImageChange == nil || after.ImageChange.Phase != "started" || !f.container.State.Running || f.container.Image != f.nextImageID || f.creates != 2 || f.removes != 1 {
		t.Fatal("unexpected rollback after new MariaDB started", after, err)
	}
}
func TestImageUpdateRestoresAnAutoInstanceThatWasDown(t *testing.T) {
	m, f := fixture(t)
	run(t, m)
	newRemote(f)
	f.container.State.Running = false
	f.container.State.Status = "exited"
	if err := imageTask(m, false); err != nil {
		t.Fatal(err)
	}
	if !f.container.State.Running || f.starts != 2 {
		t.Fatal("auto desired running was lost")
	}
}

// Une première installation épingle l'index multi-architecture : le contrôle
// dédié compare le manifeste de plateforme mais reste rattaché à cet état.
func TestFreshInstallIndexPinnedImageCheckIsShown(t *testing.T) {
	m, _ := fixture(t)
	run(t, m)
	state, err := LoadState(m.StatePath)
	if err != nil || state.PinnedImage != Repository(DefaultImage)+"@"+testDigest {
		t.Fatal("fresh install should pin the index", state.PinnedImage, err)
	}
	if _, err = m.Tasks.Run(context.Background(), "image-check", m.ImageCheckWork()); err != nil {
		t.Fatal(err)
	}
	check := m.ImageStatus()
	if check == nil || check.Pinned != state.PinnedImage || check.Active == state.PinnedImage {
		t.Fatal("check must keep both the pinned index and the platform manifest", check)
	}
	latest := m.LatestImageStatus(&state, ImageUpdatesStatus{})
	if latest == nil || latest.Status != "current" || latest.Active != check.Active {
		t.Fatal("dedicated check hidden after a fresh install", latest)
	}
	// Un ancien résultat sans Pinned reste reconnu uniquement par Active.
	legacy := *check
	legacy.Pinned, legacy.Active = "", state.PinnedImage
	if err = atomicfile.WriteJSON(m.imageStatusPath(), legacy); err != nil {
		t.Fatal(err)
	}
	if m.LatestImageStatus(&state, ImageUpdatesStatus{}) == nil {
		t.Fatal("legacy check ignored")
	}
	legacy.Active = Repository(DefaultImage) + "@" + strings.Repeat("0", 64)
	if err = atomicfile.WriteJSON(m.imageStatusPath(), legacy); err != nil {
		t.Fatal(err)
	}
	if m.LatestImageStatus(&state, ImageUpdatesStatus{}) != nil {
		t.Fatal("unrelated check accepted")
	}
}

// Une recréation simple (rotation de clé API) conserve l'index épinglé : le
// relevé périodique reste « current » et non « stale ».
func TestFreshInstallIndexPinnedStaysCurrentAfterRecreation(t *testing.T) {
	m, _ := fixture(t)
	run(t, m)
	before := imageChecksTask(t, m).Targets["jeedom"]
	if before.Status != "current" {
		t.Fatal(before)
	}
	if _, err := m.Tasks.Run(context.Background(), "api-rotate", m.RecreateAPIWork(true)); err != nil {
		t.Fatal(err)
	}
	if m.managedImageIdentity("jeedom") == before.Identity {
		t.Fatal("recreation kept the container identity")
	}
	check := m.ImageUpdatesStatus().Targets["jeedom"]
	if check.Status != "current" || check.Identity != m.managedImageIdentity("jeedom") || check.Error != "" {
		t.Fatal("index-pinned installation reported stale", check)
	}
}

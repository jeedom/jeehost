package deploy

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/jeedom/jeego/internal/atomicfile"
	"github.com/jeedom/jeego/internal/docker"
	"github.com/jeedom/jeego/internal/lock"
)

type diskEngine struct {
	*fakeEngine
	usage   docker.DiskUsage
	deleted []string
	freed   int64
}

func (e *diskEngine) DiskUsage(context.Context) (docker.DiskUsage, error) { return e.usage, nil }
func (e *diskEngine) RemoveImage(_ context.Context, id string) error {
	e.deleted = append(e.deleted, id)
	e.usage.LayersSize -= e.freed
	return nil
}
func diskID(char string) string { return "sha256:" + strings.Repeat(char, 64) }
func diskImage(id, ref string) docker.DiskImage {
	return docker.DiskImage{ID: diskID(id), RepoDigests: []string{ref + "@" + diskID(id)}, Size: 100, SharedSize: 30}
}

func TestStorageProtectsActivePendingSharedAndUnknownImages(t *testing.T) {
	m, f := fixture(t)
	run(t, m)
	core := Repository(DefaultImage)
	e := &diskEngine{fakeEngine: f, usage: docker.DiskUsage{LayersSize: 700, Images: []docker.DiskImage{
		diskImage("1", core), diskImage("b", core), diskImage("3", core), diskImage("4", core), diskImage("5", core), diskImage("6", "foreign.io/image"), diskImage("7", core), diskImage("8", Repository(MosquittoImage)),
	}}}
	e.usage.Images[2].Containers = 1 // A stopped container still holds the image.
	e.usage.Images[3].RepoTags = []string{"foreign.io/image:latest"}
	e.usage.Images[4].RepoDigests = nil // Anonymous dangling images are not adopted.
	f.others = append(f.others, docker.Container{ID: strings.Repeat("c", 64), Image: diskID("7")})
	m.Engine = func() (Engine, error) { return e, nil }
	r, err := m.Storage(context.Background())
	if err != nil || len(r.Candidates) != 1 || r.Candidates[0].ID != diskID("1") || r.ImagesBytes != 700 || r.ReclaimableBytes == nil || *r.ReclaimableBytes != 70 {
		t.Fatal(r, err)
	}
	// A missing container must not make its registered image disposable.
	f.container = nil
	r, err = m.Storage(context.Background())
	if err != nil || len(r.Candidates) != 1 {
		t.Fatal(r, err)
	}
	s, _ := LoadState(m.StatePath)
	s.ImageChange = &ImageChange{Target: core + "@" + diskID("1"), ImageID: diskID("1"), Phase: "prepared", Mode: s.Mode}
	s.Mode = "maintenance"
	if err = SaveState(m.StatePath, s); err != nil {
		t.Fatal(err)
	}
	r, err = m.Storage(context.Background())
	if err != nil || len(r.Candidates) != 0 {
		t.Fatal("pending target offered", r, err)
	}
}

func TestCleanupRevalidatesConfirmationAndUsesCommonLock(t *testing.T) {
	m, f := fixture(t)
	run(t, m)
	e := &diskEngine{fakeEngine: f, usage: docker.DiskUsage{Images: []docker.DiskImage{diskImage("1", Repository(DefaultImage))}}}
	m.Engine = func() (Engine, error) { return e, nil }
	r, err := m.Storage(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	e.usage.Images[0].Containers = 1
	if _, err = m.Tasks.Run(context.Background(), "images-clean", m.CleanImagesWork(r.Revision)); err == nil || len(e.deleted) != 0 {
		t.Fatal("stale preview deleted images", err, e.deleted)
	}
	e.usage.Images[0].Containers = 0
	l, err := lock.Acquire(m.Tasks.LockPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = m.Tasks.Run(context.Background(), "images-clean", m.CleanImagesWork(r.Revision)); err == nil {
		t.Fatal("concurrent mutation allowed")
	}
	l.Close()
	if _, err = m.Tasks.Run(context.Background(), "images-clean", m.CleanImagesWork(r.Revision)); err != nil {
		t.Fatal(err)
	}
	if len(e.deleted) != 1 || e.deleted[0] != diskID("1") || len(f.volumeRemoves) != 0 {
		t.Fatal(e.deleted, f.volumeRemoves)
	}
}

func TestStorageVolumeTotalsAndUnknownMeasurements(t *testing.T) {
	m, f := fixture(t)
	run(t, m)
	e := &diskEngine{fakeEngine: f}
	e.usage.Volumes = []docker.DiskVolume{{Name: "one", UsageData: &struct{ Size int64 }{Size: 300}}, {Name: "unknown"}}
	e.usage.Images = []docker.DiskImage{diskImage("1", Repository(DefaultImage))}
	e.usage.Images[0].SharedSize = -1
	m.Engine = func() (Engine, error) { return e, nil }
	r, err := m.Storage(context.Background())
	if err != nil || r.VolumesBytes != 300 || r.VolumesComplete || r.ReclaimableBytes != nil {
		t.Fatal(r, err)
	}
}

func TestCleanupMeasuresSpaceFreedFromSharedLayers(t *testing.T) {
	for _, freed := range []int64{0, 1024 * 1024} {
		m, f := fixture(t)
		run(t, m)
		image := diskImage("1", Repository(DefaultImage))
		image.SharedSize = image.Size // No unique layers, but cleanup can still free space.
		e := &diskEngine{fakeEngine: f, usage: docker.DiskUsage{LayersSize: 2 * 1024 * 1024, Images: []docker.DiskImage{image}}, freed: freed}
		m.Engine = func() (Engine, error) { return e, nil }
		r, err := m.Storage(context.Background())
		if err != nil || r.ReclaimableBytes == nil || *r.ReclaimableBytes != 0 {
			t.Fatal(r, err)
		}
		task, err := m.Tasks.Run(context.Background(), "images-clean", m.CleanImagesWork(r.Revision))
		if err != nil {
			t.Fatal(err)
		}
		want := "aucun espace disque libéré (couches encore partagées)"
		if freed > 0 {
			want = "1.0 Mio libérés"
		}
		if !strings.Contains(task.Step, want) || len(e.deleted) != 1 {
			t.Fatal(task.Step, e.deleted)
		}
	}
}

func TestDockerHubReferenceNormalizationAndPlannedImageProtection(t *testing.T) {
	m, f := fixture(t)
	run(t, m)
	s, _ := LoadState(m.StatePath)
	s.Settings.Image = MosquittoImage
	s.PinnedImage = Repository(MosquittoImage) + "@" + testDigest
	s.Phase = "planned"
	s.ImageID = ""
	s.ContainerID = ""
	if err := SaveState(m.StatePath, s); err != nil {
		t.Fatal(err)
	}
	e := &diskEngine{fakeEngine: f, usage: docker.DiskUsage{Images: []docker.DiskImage{
		{ID: diskID("1"), RepoDigests: []string{"eclipse-mosquitto@" + testDigest}},
		{ID: diskID("2"), RepoDigests: []string{"eclipse-mosquitto@" + diskID("2")}},
	}}}
	m.Engine = func() (Engine, error) { return e, nil }
	r, err := m.Storage(context.Background())
	if err != nil || len(r.Candidates) != 1 || r.Candidates[0].ID != diskID("2") {
		t.Fatal(r, err)
	}
}

// Keep the real service lifecycle and container inventory behind the disk fake.
type serviceDiskEngine struct {
	Engine
	usage   docker.DiskUsage
	deleted []string
}

func (e *serviceDiskEngine) DiskUsage(context.Context) (docker.DiskUsage, error) {
	return e.usage, nil
}
func (e *serviceDiskEngine) RemoveImage(_ context.Context, id string) error {
	e.deleted = append(e.deleted, id)
	return nil
}

func TestRemovedServiceImagesCanBeCleanedWithoutDeletingData(t *testing.T) {
	m, engine, definition := catalogFixture(t)
	if err := runCatalog(m, definition, "install", ServiceRequest{}); err != nil {
		t.Fatal(err)
	}
	engine.next = true
	if err := runCatalog(m, definition, "update", ServiceRequest{}); err != nil {
		t.Fatal(err)
	}
	volume := engine.volumes["jeego-stack-data"]
	repository := Repository(definition.Containers[0].Image)
	disk := &serviceDiskEngine{Engine: engine, usage: docker.DiskUsage{Images: []docker.DiskImage{
		diskImage("b", repository), diskImage("f", repository), diskImage("3", "foreign.io/image"),
	}}}
	m.Engine = func() (Engine, error) { return disk, nil }
	for _, action := range []string{"stop", "remove"} {
		if err := runCatalog(m, definition, action, ServiceRequest{}); err != nil {
			t.Fatal(err)
		}
		report, err := m.Storage(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if action == "stop" {
			if len(report.Candidates) != 0 {
				t.Fatal("stopped service images offered for cleanup", report)
			}
			continue
		}
		if len(report.Candidates) != 2 || report.Candidates[0].ID != testImageID || report.Candidates[1].ID != diskID("f") || report.ReclaimableBytes == nil || *report.ReclaimableBytes != 140 {
			t.Fatal("removed service current and previous images not reclaimable", report)
		}
		// A stopped, unrelated container still reserves a removed service's image.
		engine.others = []docker.Container{{ID: strings.Repeat("9", 64), Image: testImageID}}
		if _, err = m.Tasks.Run(context.Background(), "images-clean", m.CleanImagesWork(report.Revision)); err == nil || len(disk.deleted) != 0 {
			t.Fatal("stale preview allowed cleanup", err, disk.deleted)
		}
		report, err = m.Storage(context.Background())
		if err != nil || len(report.Candidates) != 1 || report.Candidates[0].ID != diskID("f") {
			t.Fatal("shared image offered for cleanup", report, err)
		}
		if _, err = m.Tasks.Run(context.Background(), "images-clean", m.CleanImagesWork(report.Revision)); err != nil || !reflect.DeepEqual(disk.deleted, []string{diskID("f")}) {
			t.Fatal("removed service cleanup failed", err, disk.deleted)
		}
	}
	m.Engine = func() (Engine, error) { return engine, nil }
	if err := runCatalog(m, definition, "install", ServiceRequest{}); err != nil {
		t.Fatal("service cannot be reinstalled after cleanup", err)
	}
	if !reflect.DeepEqual(engine.volumes["jeego-stack-data"], volume) || len(engine.volumeRemoves) != 0 {
		t.Fatal("cleanup or reinstallation changed service data")
	}
}

func TestRemovedMosquittoImagesBecomeReclaimable(t *testing.T) {
	m, engine, _ := setupBroker(t)
	// Distinct images from Jeedom, so its state does not reserve either one.
	engine.nextDigest, engine.nextImageID = diskID("1"), diskID("2")
	if err := runBroker(m, "install"); err != nil {
		t.Fatal(err)
	}
	engine.nextDigest, engine.nextImageID = diskID("3"), diskID("4")
	if err := runBroker(m, "update"); err != nil {
		t.Fatal(err)
	}
	repository := Repository(MosquittoImage)
	disk := &serviceDiskEngine{Engine: engine, usage: docker.DiskUsage{Images: []docker.DiskImage{
		diskImage("2", repository), diskImage("4", repository),
	}}}
	m.Engine = func() (Engine, error) { return disk, nil }
	if err := runBroker(m, "stop"); err != nil {
		t.Fatal(err)
	}
	report, err := m.Storage(context.Background())
	if err != nil || len(report.Candidates) != 0 {
		t.Fatal("stopped broker images offered for cleanup", report, err)
	}
	broker := engine.broker
	engine.broker = nil
	report, err = m.Storage(context.Background())
	if err != nil || len(report.Candidates) != 0 {
		t.Fatal("missing registered broker images offered for cleanup", report, err)
	}
	engine.broker = broker
	if err = runBroker(m, "remove"); err != nil {
		t.Fatal(err)
	}
	state, err := m.loadMosquitto()
	if err != nil || state.Removed == nil || !*state.Removed {
		t.Fatal("broker removal intent not persisted", state, err)
	}
	// A broker removed before this version is also eligible for cleanup.
	state.Removed = nil
	if err = atomicfile.WriteJSON(m.mosquittoPath(), state); err != nil {
		t.Fatal(err)
	}
	report, err = m.Storage(context.Background())
	if err != nil || len(report.Candidates) != 2 || report.Candidates[0].ID != diskID("2") || report.Candidates[1].ID != diskID("4") {
		t.Fatal("removed broker current and previous images not reclaimable", report, err)
	}
	if _, err = m.Tasks.Run(context.Background(), "images-clean", m.CleanImagesWork(report.Revision)); err != nil || !reflect.DeepEqual(disk.deleted, []string{diskID("2"), diskID("4")}) || len(engine.volumeRemoves) != 0 {
		t.Fatal("broker cleanup failed or removed data", err, disk.deleted, engine.volumeRemoves)
	}
	// Reinstallation fetches its image again and a failed creation reserves it.
	m.Engine = func() (Engine, error) { return engine, nil }
	engine.createFailure = true
	pulls := engine.pulls
	if err = runBroker(m, "install"); err == nil || engine.pulls <= pulls {
		t.Fatal("reinstallation did not download its cleaned image", err, engine.pulls, pulls)
	}
	m.Engine = func() (Engine, error) { return disk, nil }
	report, err = m.Storage(context.Background())
	if err != nil || len(report.Candidates) != 0 {
		t.Fatal("interrupted broker reinstallation images offered for cleanup", report, err)
	}
}

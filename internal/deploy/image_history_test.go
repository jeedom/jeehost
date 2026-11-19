package deploy

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/jeedom/jeego/internal/atomicfile"
	"github.com/jeedom/jeego/internal/docker"
)

func previousImage(repository, id string) PreviousImage {
	return PreviousImage{Reference: repository + ":v" + id, PinnedImage: repository + "@" + diskID(id), ImageID: diskID(id)}
}

func TestImageHistoryKeepsTwoDistinctPreviousImages(t *testing.T) {
	repo := Repository(DefaultImage)
	a, b, c, d := previousImage(repo, "1"), previousImage(repo, "2"), previousImage(repo, "3"), previousImage(repo, "4")
	history := rememberImage(nil, a, b.PinnedImage)
	history = rememberImage(history, b, c.PinnedImage)
	history = rememberImage(history, c, d.PinnedImage)
	if !reflect.DeepEqual(history, []PreviousImage{c, b}) {
		t.Fatal(history)
	}
	if got := rememberImage(history, d, d.PinnedImage); !reflect.DeepEqual(got, history) {
		t.Fatal("same image changed history", got)
	}
	if got := rememberImage(history, d, c.PinnedImage); !reflect.DeepEqual(got, []PreviousImage{d, b}) {
		t.Fatal("revert lost the image just left", got)
	}
	for _, invalid := range [][]PreviousImage{{a, a}, {a, b, c}, {previousImage("foreign.io/core", "1")}} {
		if validateImageHistory(repo, invalid) == nil {
			t.Fatal("invalid history accepted", invalid)
		}
	}
}

func TestImageRevertUsesExactLocalDigestAndPreservesStoppedMode(t *testing.T) {
	m, f := fixture(t)
	run(t, m)
	before, _ := LoadState(m.StatePath)
	newRemote(f)
	if err := imageTask(m, false); err != nil {
		t.Fatal(err)
	}
	updated, _ := LoadState(m.StatePath)
	if len(updated.ImageHistory) != 1 || updated.ImageHistory[0].PinnedImage != before.PinnedImage {
		t.Fatal(updated.ImageHistory)
	}
	updated.Mode, updated.Desired = "manual", "stopped"
	f.container.State.Running = false
	f.container.State.Status = "exited"
	if err := SaveState(m.StatePath, updated); err != nil {
		t.Fatal(err)
	}
	pulls, calls := f.pulls, f.platformCalls
	f.resolveErr = errors.New("registry offline")
	if _, err := m.Tasks.Run(context.Background(), "image-revert", m.replaceImageWork(replacementOptions{revert: before.PinnedImage})); err != nil {
		t.Fatal(err)
	}
	after, err := LoadState(m.StatePath)
	if err != nil || after.PinnedImage != before.PinnedImage || after.ImageID != before.ImageID || after.Mode != "manual" || after.Desired != "stopped" || f.container.State.Running || after.ImageChange != nil {
		t.Fatal(after, err)
	}
	if len(after.ImageHistory) != 1 || after.ImageHistory[0].PinnedImage != updated.PinnedImage || f.pulls != pulls || f.platformCalls != calls || len(f.volumeRemoves) != 0 {
		t.Fatal("revert changed image identity or storage", after)
	}
	stops := f.stops
	if _, err = m.Tasks.Run(context.Background(), "image-revert", m.replaceImageWork(replacementOptions{revert: updated.PinnedImage + "0"})); err == nil || f.stops != stops {
		t.Fatal("unknown image changed Docker", err)
	}
}

func TestImageRevertResumeKeepsTargetAndHistory(t *testing.T) {
	m, f := fixture(t)
	run(t, m)
	before, _ := LoadState(m.StatePath)
	newRemote(f)
	if err := imageTask(m, false); err != nil {
		t.Fatal(err)
	}
	updated, _ := LoadState(m.StatePath)
	f.startErr = errors.New("interrupted")
	if _, err := m.Tasks.Run(context.Background(), "image-revert", m.replaceImageWork(replacementOptions{revert: before.PinnedImage})); err == nil {
		t.Fatal("expected interruption")
	}
	pending, _ := LoadState(m.StatePath)
	if pending.ImageChange == nil || pending.ImageChange.Target != before.PinnedImage || !reflect.DeepEqual(pending.ImageHistory, updated.ImageHistory) {
		t.Fatal(pending)
	}
	f.startErr = nil
	f.resolveErr = errors.New("offline")
	if err := imageTask(m, false); err != nil {
		t.Fatal(err)
	}
	after, _ := LoadState(m.StatePath)
	if after.PinnedImage != before.PinnedImage || after.ImageChange != nil || len(after.ImageHistory) != 1 || after.ImageHistory[0].PinnedImage != updated.PinnedImage {
		t.Fatal(after)
	}
}

func TestMosquittoRevertPreservesDataAndCanReturnToNewImage(t *testing.T) {
	m, e, _ := setupBroker(t)
	if err := runBroker(m, "install"); err != nil {
		t.Fatal(err)
	}
	before, _ := m.loadMosquitto()
	dataPath := filepath.Join(e.dataPath, "mosquitto.db")
	if err := os.WriteFile(dataPath, []byte("retained-data"), 0600); err != nil {
		t.Fatal(err)
	}
	newRemote(e.fakeEngine)
	if err := runBroker(m, "update"); err != nil {
		t.Fatal(err)
	}
	updated, _ := m.loadMosquitto()
	if len(updated.ImageHistory) != 1 || updated.ImageHistory[0].PinnedImage != before.PinnedImage {
		t.Fatal(updated)
	}
	e.resolveErr = errors.New("offline")
	pulls, calls := e.pulls, e.platformCalls
	for _, target := range []string{before.PinnedImage, updated.PinnedImage} {
		if _, err := m.Tasks.Run(context.Background(), "mosquitto-revert", m.MosquittoRevertWork(target)); err != nil {
			t.Fatal(err)
		}
		after, err := m.loadMosquitto()
		if err != nil || after.PinnedImage != target || !e.broker.State.Running || len(after.ImageHistory) != 1 || after.ImageHistory[0].PinnedImage == target {
			t.Fatal(after, err)
		}
	}
	data, err := os.ReadFile(dataPath)
	if err != nil || string(data) != "retained-data" || e.pulls != pulls || e.platformCalls != calls || len(e.volumeRemoves) != 0 {
		t.Fatal("data or exact image changed", err)
	}
}

func TestStorageProtectsBothImageHistories(t *testing.T) {
	m, f := fixture(t)
	run(t, m)
	core, broker := Repository(DefaultImage), Repository(MosquittoImage)
	s, _ := LoadState(m.StatePath)
	s.ImageHistory = []PreviousImage{previousImage(core, "1"), previousImage(core, "2")}
	if err := SaveState(m.StatePath, s); err != nil {
		t.Fatal(err)
	}
	service := MosquittoState{SchemaVersion: 1, ID: s.ID, JeedomID: s.ID, Reference: MosquittoImage, PinnedImage: broker + "@" + diskID("9"), ImageID: diskID("9"), ConfigRoot: t.TempDir(), ImageHistory: []PreviousImage{previousImage(broker, "3"), previousImage(broker, "4")}}
	service.ContainerID = s.ContainerID // Installed broker, even if its container is missing.
	if err := atomicfile.WriteJSON(m.mosquittoPath(), service); err != nil {
		t.Fatal(err)
	}
	e := &diskEngine{fakeEngine: f, usage: docker.DiskUsage{Images: []docker.DiskImage{diskImage("1", core), diskImage("2", core), diskImage("3", broker), diskImage("4", broker), diskImage("5", core)}}}
	m.Engine = func() (Engine, error) { return e, nil }
	r, err := m.Storage(context.Background())
	if err != nil || len(r.Candidates) != 1 || r.Candidates[0].ID != diskID("5") {
		t.Fatal("history offered for cleanup", r, err)
	}
}

func TestImageRevertRejectsChangedIdentityBeforeStopping(t *testing.T) {
	m, f := fixture(t)
	run(t, m)
	before, _ := LoadState(m.StatePath)
	newRemote(f)
	if err := imageTask(m, false); err != nil {
		t.Fatal(err)
	}
	s, _ := LoadState(m.StatePath)
	s.ImageHistory[0].ImageID = diskID("9")
	if err := SaveState(m.StatePath, s); err != nil {
		t.Fatal(err)
	}
	stops, removes := f.stops, f.removes
	if _, err := m.Tasks.Run(context.Background(), "image-revert", m.replaceImageWork(replacementOptions{revert: before.PinnedImage})); err == nil || f.stops != stops || f.removes != removes || !f.container.State.Running {
		t.Fatal("changed image interrupted Jeedom", err)
	}
}

func TestImageRevertDownloadsOnlyTheRecordedDigestIfMissing(t *testing.T) {
	m, f := fixture(t)
	run(t, m)
	before, _ := LoadState(m.StatePath)
	newRemote(f)
	if err := imageTask(m, false); err != nil {
		t.Fatal(err)
	}
	f.pulled = false
	f.resolveErr = errors.New("tag unavailable")
	pulls := f.pulls
	if _, err := m.Tasks.Run(context.Background(), "image-revert", m.replaceImageWork(replacementOptions{revert: before.PinnedImage})); err != nil {
		t.Fatal(err)
	}
	after, _ := LoadState(m.StatePath)
	if f.pulls != pulls+1 || after.PinnedImage != before.PinnedImage || after.ImageID != before.ImageID {
		t.Fatal(after)
	}
}

func TestMosquittoRevertResumeKeepsPreviousImages(t *testing.T) {
	m, e, _ := setupBroker(t)
	if err := runBroker(m, "install"); err != nil {
		t.Fatal(err)
	}
	before, _ := m.loadMosquitto()
	newRemote(e.fakeEngine)
	if err := runBroker(m, "update"); err != nil {
		t.Fatal(err)
	}
	updated, _ := m.loadMosquitto()
	e.removeFailure = true
	if _, err := m.Tasks.Run(context.Background(), "mosquitto-revert", m.MosquittoRevertWork(before.PinnedImage)); err == nil {
		t.Fatal("expected interruption")
	}
	pending, _ := m.loadMosquitto()
	if pending.Replacement == nil || pending.Replacement.PinnedImage != before.PinnedImage || !reflect.DeepEqual(pending.ImageHistory, updated.ImageHistory) {
		t.Fatal(pending)
	}
	e.removeFailure = false
	e.resolveErr = errors.New("offline")
	if err := runBroker(m, "update"); err != nil {
		t.Fatal(err)
	}
	after, err := m.loadMosquitto()
	if err != nil || after.PinnedImage != before.PinnedImage || after.Replacement != nil || len(after.ImageHistory) != 1 || after.ImageHistory[0].PinnedImage != updated.PinnedImage {
		t.Fatal(after, err)
	}
}

package deploy

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/jeedom/jeego/internal/docker"
	"github.com/jeedom/jeego/internal/lock"
	"github.com/jeedom/jeego/internal/tasks"
)

type storageEngine interface {
	DiskUsage(context.Context) (docker.DiskUsage, error)
	RemoveImage(context.Context, string) error
}

type UnusedImage struct {
	ID         string   `json:"id"`
	References []string `json:"references"`
	Size       int64    `json:"size_bytes"`
}

type StorageReport struct {
	ImagesBytes      int64         `json:"images_bytes"`
	VolumesBytes     int64         `json:"volumes_bytes"`
	VolumesComplete  bool          `json:"volumes_complete"`
	ReclaimableBytes *int64        `json:"reclaimable_bytes"`
	Candidates       []UnusedImage `json:"candidates"`
	Revision         string        `json:"revision"`
}

func (m *Manager) Storage(ctx context.Context) (StorageReport, error) {
	l, err := lock.AcquireRead(m.Tasks.LockPath)
	if err != nil {
		return StorageReport{}, err
	}
	defer l.Close()
	return m.storage(ctx)
}

func (m *Manager) storage(ctx context.Context) (StorageReport, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	e, _, err := m.connectEngine(ctx)
	if err != nil {
		return StorageReport{}, err
	}
	defer e.Close()
	reader, ok := e.(storageEngine)
	if !ok {
		return StorageReport{}, errors.New("mesure du stockage Docker indisponible")
	}
	usage, err := reader.DiskUsage(ctx)
	if err != nil {
		return StorageReport{}, err
	}
	protected := map[string]bool{}
	repositories := map[string]bool{}
	protect := func(id, ref string) { protected[id] = true; protected[imageIdentity(ref)] = true }
	s, err := LoadState(m.StatePath)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return StorageReport{}, err
	}
	if err == nil {
		repositories[imageRepository(s.Settings.Image)] = true
		protect(s.ImageID, s.PinnedImage)
		for _, image := range s.ImageHistory {
			protect(image.ImageID, image.PinnedImage)
		}
		if s.ImageChange != nil {
			protect(s.ImageChange.ImageID, s.ImageChange.Target)
		}
	}
	broker, err := m.loadMosquitto()
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return StorageReport{}, err
	}
	if err == nil {
		repositories[imageRepository(broker.Reference)] = true
		if !broker.isRemoved() {
			protect(broker.ImageID, broker.PinnedImage)
			for _, image := range broker.ImageHistory {
				protect(image.ImageID, image.PinnedImage)
			}
		}
		if broker.Replacement != nil {
			protect(broker.Replacement.ImageID, broker.Replacement.PinnedImage)
		}
	}
	entries, readErr := os.ReadDir(filepath.Join(filepath.Dir(m.StatePath), "services"))
	if readErr != nil && !errors.Is(readErr, os.ErrNotExist) {
		return StorageReport{}, readErr
	}
	for _, entry := range entries {
		if filepath.Ext(entry.Name()) != ".json" {
			continue
		}
		state, err := m.loadServiceState(strings.TrimSuffix(entry.Name(), ".json"))
		if err != nil {
			return StorageReport{}, err
		}
		plans := []ServicePlan{state.Current}
		if state.Pending != nil {
			plans = append(plans, *state.Pending)
		}
		for _, plan := range plans {
			for _, member := range plan.Members {
				repositories[imageRepository(member.Reference)] = true
				// Removed services retain their definition and image references for
				// reinstallation, but no longer reserve current or previous images.
				if state.Removed {
					continue
				}
				protect(member.ImageID, member.PinnedImage)
				for _, previous := range member.ImageHistory {
					protect(previous.ImageID, previous.PinnedImage)
				}
			}
		}
	}
	// Container references include stopped and foreign containers. Even engines
	// without per-image reference counts must never offer one of their images.
	containers, err := e.Containers(ctx)
	if err != nil {
		return StorageReport{}, err
	}
	for _, c := range containers {
		protected[c.Image] = true
	}
	r := StorageReport{ImagesBytes: usage.LayersSize, VolumesComplete: true, Candidates: []UnusedImage{}}
	for _, v := range usage.Volumes {
		if v.UsageData == nil || v.UsageData.Size < 0 {
			r.VolumesComplete = false
			continue
		}
		r.VolumesBytes += v.UsageData.Size
	}
	var reclaimable int64
	complete := true
	seen := map[string]bool{}
	for _, image := range usage.Images {
		if seen[image.ID] {
			continue
		}
		seen[image.ID] = true
		if !digestPattern.MatchString(image.ID) || protected[image.ID] || image.Containers != 0 {
			continue
		}
		refs := append(slices.Clone(image.RepoDigests), image.RepoTags...)
		managed := false
		for _, ref := range refs {
			if ref == "<none>:<none>" || ref == "<none>@<none>" {
				continue
			}
			if protected[imageIdentity(ref)] || !repositories[imageRepository(ref)] {
				managed = false
				break
			}
			managed = true
		}
		// Unidentified dangling images and aliases in other repositories are kept.
		if !managed {
			continue
		}
		slices.Sort(refs)
		r.Candidates = append(r.Candidates, UnusedImage{ID: image.ID, References: refs, Size: image.Size})
		if image.Size < 0 || image.SharedSize < 0 || image.SharedSize > image.Size {
			complete = false
		} else {
			reclaimable += image.Size - image.SharedSize
		}
	}
	slices.SortFunc(r.Candidates, func(a, b UnusedImage) int { return strings.Compare(a.ID, b.ID) })
	ids := make([]string, 0, len(r.Candidates))
	for _, image := range r.Candidates {
		ids = append(ids, image.ID)
	}
	r.Revision = fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Join(ids, "\n"))))
	if complete {
		r.ReclaimableBytes = &reclaimable
	}
	return r, nil
}

// The revision binds confirmation to the preview. Recalculate under the common
// mutation lock and let Docker enforce references again at deletion time.
func (m *Manager) CleanImagesWork(revision string) tasks.Work {
	return func(ctx context.Context, p *tasks.Progress) error {
		if m.Reason != "" {
			return errors.New(m.Reason)
		}
		ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
		defer cancel()
		r, err := m.storage(ctx)
		if err != nil {
			return err
		}
		if revision == "" || revision != r.Revision {
			return errors.New("liste des images modifiée ; actualisez et confirmez à nouveau le nettoyage")
		}
		e, _, err := m.connectEngine(ctx)
		if err != nil {
			return err
		}
		defer e.Close()
		cleaner, ok := e.(storageEngine)
		if !ok {
			return errors.New("nettoyage Docker indisponible")
		}
		for _, image := range r.Candidates {
			if err = p.Step("Suppression de l’image inutilisée " + image.ID); err != nil {
				return err
			}
			if err = cleaner.RemoveImage(ctx, image.ID); err != nil {
				return fmt.Errorf("nettoyage interrompu, images déjà supprimées conservées dans l’historique : %w", err)
			}
			if err = p.Step("Image supprimée : " + image.ID); err != nil {
				return err
			}
		}
		result := fmt.Sprintf("Nettoyage terminé : %d image(s) supprimée(s)", len(r.Candidates))
		// Unique layer sizes are only a lower bound: layers shared solely by
		// cleanup candidates can also disappear when the last image is removed.
		if after, err := cleaner.DiskUsage(ctx); err == nil && r.ImagesBytes >= 0 && after.LayersSize >= 0 && after.LayersSize <= r.ImagesBytes {
			freed := r.ImagesBytes - after.LayersSize
			if freed == 0 {
				result += " · aucun espace disque libéré (couches encore partagées)"
			} else {
				result += fmt.Sprintf(" · %.1f Mio libérés", float64(freed)/(1024*1024))
			}
		} else {
			result += " · gain disque indisponible"
		}
		return p.Step(result)
	}
}

// Docker Hub omits docker.io/library in local RepoTags and RepoDigests.
func imageRepository(ref string) string {
	repo := Repository(ref)
	if !strings.Contains(repo, "/") {
		return "docker.io/library/" + repo
	}
	host, path, _ := strings.Cut(repo, "/")
	if !strings.ContainsAny(host, ".:") && host != "localhost" {
		return "docker.io/" + repo
	}
	if host == "index.docker.io" || host == "registry-1.docker.io" {
		host = "docker.io"
	}
	if host == "docker.io" && !strings.Contains(path, "/") {
		path = "library/" + path
	}
	return host + "/" + path
}
func imageIdentity(ref string) string {
	repo := Repository(ref)
	return imageRepository(ref) + strings.TrimPrefix(ref, repo)
}

package docker

import (
	"encoding/hex"
	"fmt"
	"strings"
	"time"
)

type pullEvent struct {
	ID, Status     string
	ProgressDetail struct{ Current, Total int64 }
}

type pullLayer struct {
	downloaded, extracted, transferred bool
	size                               int64 // compressed bytes, common weight for both phases
	download, extract                  float64
}

// Only known statuses, hexadecimal layer IDs and numeric counters may reach
// task logs. Docker's raw status/progress strings can contain registry secrets.
type pullProgress struct {
	report       func(string, int) error
	percent      int
	layers       map[string]pullLayer
	latest, sent string
	last         time.Time
}

func newPullProgress(report func(string, int) error) *pullProgress {
	return &pullProgress{report: report, layers: make(map[string]pullLayer)}
}

func (p *pullProgress) update(event pullEvent) {
	if p == nil || p.report == nil {
		return
	}
	id := strings.TrimPrefix(event.ID, "sha256:")
	if len(id) != 12 && len(id) != 64 {
		return
	}
	if _, err := hex.DecodeString(id); err != nil {
		return
	}
	id = id[:12] // Docker streams use both short and full layer digests.
	layer, exists := p.layers[id]
	if !exists && len(p.layers) >= 1024 {
		return
	}
	var status string
	switch event.Status {
	case "Pulling fs layer", "Waiting":
		status = "En attente"
	case "Downloading":
		layer.transferred = true
		if layer.size == 0 && event.ProgressDetail.Total > 0 {
			layer.size = event.ProgressDetail.Total
		}
		layer.download = max(layer.download, fraction(event))
		status = "Téléchargement"
	case "Verifying Checksum":
		status = "Vérification"
	case "Download complete":
		layer.transferred = true
		status, layer.downloaded = "Téléchargée", true
	case "Extracting":
		layer.transferred = true
		layer.extract = max(layer.extract, fraction(event))
		status, layer.downloaded = "Extraction", true
	case "Pull complete":
		layer.transferred = true
		status, layer.downloaded, layer.extracted = "Extraite", true, true
	case "Already exists":
		status, layer.downloaded, layer.extracted = "Déjà présente", true, true
	default:
		return
	}
	if layer.downloaded {
		layer.download = 1
	}
	if layer.extracted {
		layer.extract = 1
	}
	p.layers[id] = layer
	downloaded, extracted := 0, 0
	for _, layer := range p.layers {
		if layer.downloaded {
			downloaded++
		}
		if layer.extracted {
			extracted++
		}
	}
	detail := ""
	if event.Status == "Downloading" || event.Status == "Extracting" {
		current, total := max(0, event.ProgressDetail.Current), event.ProgressDetail.Total
		if total > 0 {
			percent := int(min(100.0, float64(current)/float64(total)*100))
			detail = fmt.Sprintf(" : %d %% (%s / %s)", percent, pullBytes(current), pullBytes(total))
		} else if current > 0 {
			detail = " : " + pullBytes(current)
		}
	}
	p.latest = fmt.Sprintf("Image : %d couches détectées · %d téléchargées · %d extraites — Couche %s : %s%s", len(p.layers), downloaded, extracted, id[:12], status, detail)
}

func fraction(event pullEvent) float64 {
	if event.ProgressDetail.Total <= 0 {
		return 0
	}
	return min(1, float64(max(0, event.ProgressDetail.Current))/float64(event.ProgressDetail.Total))
}

// Each layer contributes its compressed size to each half of the job. Docker
// can extract one layer while downloading others. If no manifest is available,
// weight unknown layers by the mean observed size until Docker supplies a total.
func (p *pullProgress) overallPercent() int {
	var bytes, done, unknownDone float64
	var known, unknown int
	var transferReported bool
	for _, layer := range p.layers {
		completed := (layer.download + layer.extract) / 2
		transferReported = transferReported || layer.transferred
		if layer.size > 0 {
			known++
			bytes += float64(layer.size)
			done += float64(layer.size) * completed
		} else {
			unknown++
			unknownDone += completed
		}
	}
	if known == 0 {
		// Without byte totals, count completed phases across the announced layers.
		// Cached-layer announcements alone can precede discovery of the payload.
		if unknown == 0 || !transferReported {
			return 0
		}
		return min(99, int(100*unknownDone/float64(unknown)))
	}
	mean := bytes / float64(known)
	return min(99, int(100*(done+mean*unknownDone)/(bytes+mean*float64(unknown))))
}

// Coalesce the many per-layer frames before persisting progress to flash.
// Flush at EOF so even a fast pull retains its final reported state.
func (p *pullProgress) flush(now time.Time, force bool) error {
	if p == nil || p.report == nil || p.latest == "" || (!force && !p.last.IsZero() && now.Sub(p.last) < 2*time.Second) {
		return nil
	}
	percent := max(p.percent, p.overallPercent())
	if p.latest == p.sent && percent == p.percent {
		return nil
	}
	p.percent = percent
	if err := p.report(p.latest, p.percent); err != nil {
		return err
	}
	p.sent, p.last = p.latest, now
	return nil
}

func pullBytes(bytes int64) string {
	value := float64(bytes)
	for _, unit := range []string{"o", "Kio", "Mio", "Gio", "Tio"} {
		if value < 1024 || unit == "Tio" {
			return fmt.Sprintf("%.1f %s", value, unit)
		}
		value /= 1024
	}
	return ""
}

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

type pullLayer struct{ downloaded, extracted bool }

// Only known statuses, hexadecimal layer IDs and numeric counters may reach
// task logs. Docker's raw status/progress strings can contain registry secrets.
type pullProgress struct {
	report       func(string) error
	layers       map[string]pullLayer
	latest, sent string
	last         time.Time
}

func newPullProgress(report func(string) error) *pullProgress {
	return &pullProgress{report: report, layers: make(map[string]pullLayer)}
}

func (p *pullProgress) update(event pullEvent) {
	if p.report == nil {
		return
	}
	id := strings.TrimPrefix(event.ID, "sha256:")
	if len(id) != 12 && len(id) != 64 {
		return
	}
	if _, err := hex.DecodeString(id); err != nil {
		return
	}
	layer, exists := p.layers[id]
	if !exists && len(p.layers) >= 1024 {
		return
	}
	var status string
	switch event.Status {
	case "Pulling fs layer", "Waiting":
		status = "En attente"
	case "Downloading":
		status = "Téléchargement"
	case "Verifying Checksum":
		status = "Vérification"
	case "Download complete":
		status, layer.downloaded = "Téléchargée", true
	case "Extracting":
		status, layer.downloaded = "Extraction", true
	case "Pull complete":
		status, layer.downloaded, layer.extracted = "Extraite", true, true
	case "Already exists":
		status, layer.downloaded, layer.extracted = "Déjà présente", true, true
	default:
		return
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

// Coalesce the many per-layer frames before persisting progress to flash.
// Flush at EOF so even a fast pull retains its final reported state.
func (p *pullProgress) flush(now time.Time, force bool) error {
	if p.report == nil || p.latest == "" || p.latest == p.sent || (!force && !p.last.IsZero() && now.Sub(p.last) < 2*time.Second) {
		return nil
	}
	if err := p.report(p.latest); err != nil {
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

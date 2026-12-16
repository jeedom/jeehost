package provision

import (
	"bufio"
	"compress/gzip"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Read one rotation as well: logrotate can run between the upgrade and the
// first visit to the Host tab. An unreadable or oversized log is not a zero.
func scanUpgradeLog(path string, visit func(string)) bool {
	found := false
	for _, suffix := range []string{".1.gz", ".1", ""} {
		f, err := os.Open(path + suffix)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return false
		}
		defer f.Close()
		var reader io.Reader = f
		if suffix == ".1.gz" {
			gz, err := gzip.NewReader(f)
			if err != nil {
				return false
			}
			defer gz.Close()
			reader = gz
		}
		limited := &io.LimitedReader{R: reader, N: 4 << 20}
		s := bufio.NewScanner(limited)
		s.Buffer(nil, 1<<20)
		for s.Scan() {
			visit(s.Text())
		}
		if s.Err() != nil || limited.N == 0 {
			return false
		}
		found = true
	}
	return found
}

// APT touches upgrade-stamp only after success, including an empty run.
// Find its start before counting committed transactions: there may be several
// in a single run, or multiple runs on the same day. Ignore download-only
// activity after the stamp and never count the proposed package list.
func (m Maintainer) unattendedCount(last time.Time) *int {
	var start time.Time
	empty := false
	log := filepath.Join(m.Root, "var/log/unattended-upgrades/unattended-upgrades.log")
	ok := scanUpgradeLog(log, func(line string) {
		timestamp, message, found := strings.Cut(line, " INFO ")
		if !found || len(timestamp) < len(time.DateTime) {
			return
		}
		at, err := time.ParseInLocation(time.DateTime, timestamp[:len(time.DateTime)], time.Local)
		if err != nil || at.After(last) {
			return
		}
		switch message {
		case "Starting unattended upgrades script", "Démarrage du script de mise à niveau automatique":
			start, empty = at, false
		case "No packages found that can be upgraded unattended and no pending auto-removals",
			"Aucun paquet à mettre à niveau automatiquement ni à supprimer automatiquement":
			empty = true
		}
	})
	if !ok || start.IsZero() || last.Sub(start) > 24*time.Hour {
		return nil
	}
	total := 0
	if empty {
		return &total
	}

	automatic, packages := false, 0
	ok = scanUpgradeLog(filepath.Join(m.Root, "var/log/apt/history.log"), func(line string) {
		key, value, _ := strings.Cut(line, ":")
		switch key {
		case "Start-Date":
			automatic, packages = false, 0
		case "Commandline":
			args := strings.Fields(value)
			automatic = len(args) > 0 && (args[0] == "unattended-upgrade" || args[0] == "/usr/bin/unattended-upgrade")
		case "Upgrade":
			packages += strings.Count(value, " (")
		case "Error":
			automatic = false
		case "End-Date":
			at, err := time.ParseInLocation(time.DateTime, strings.TrimSpace(value), time.Local)
			if automatic && err == nil && !at.Before(start) && !at.After(last) {
				total += packages
			}
			automatic = false
		}
	})
	if !ok || total == 0 {
		return nil
	}
	return &total
}

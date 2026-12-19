package provision

import (
	"context"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jeedom/jeehost/internal/atomicfile"
)

// The image generator installs jeehost.conf in /run. Reset that calendar (or
// Debian's own) in a later drop-in, leaving the image metadata untouched.
const unattendedTimer = "etc/systemd/system/apt-daily-upgrade.timer.d/zz-jeehost.conf"
const frequencyPrefix = "# Jeehost frequency="

func ValidUnattendedFrequency(value string) bool {
	return value == "daily" || value == "weekly" || value == "monthly"
}

func (m Maintainer) firstUnattendedSetup() bool {
	return m.updateTime(unattendedTimer) == nil && m.updateTime(unattendedConfig) == nil &&
		m.updateTime("usr/share/jeehost-image/image.json") == nil &&
		m.updateTime("etc/apt/apt.conf.d/99zz-jeedom-security-upgrades") == nil
}

func (m Maintainer) unattendedFrequency(enabled bool) string {
	if data, err := os.ReadFile(filepath.Join(m.Root, unattendedTimer)); err == nil {
		line, _, _ := strings.Cut(string(data), "\n")
		if value, ok := strings.CutPrefix(line, frequencyPrefix); ok && ValidUnattendedFrequency(value) {
			return value
		}
	}
	var image map[string]any
	if atomicfile.ReadJSON(filepath.Join(m.Root, "usr/share/jeehost-image/image.json"), &image) == nil {
		if frequency, _ := image["unattended_frequency"].(string); ValidUnattendedFrequency(frequency) {
			return frequency
		}
	}
	// Keep the daily Debian timer on existing installations. A first opt-in
	// on bare Debian gets a monthly schedule, without enabling anything on GET.
	if !enabled && m.firstUnattendedSetup() {
		return "monthly"
	}
	return "daily"
}

// Match the per-machine slot used by the image generator. Avoid 02:00, which
// can be skipped during the spring time change. Never persist the machine ID.
func unattendedCalendar(frequency string, id []byte) string {
	day := binary.BigEndian.Uint32(id)
	hour := binary.BigEndian.Uint32(id[4:]) % 23
	if hour >= 2 {
		hour++
	}
	date := "*-*-*"
	switch frequency {
	case "monthly":
		date = fmt.Sprintf("*-*-%02d", day%28+1)
	case "weekly":
		date = []string{"Mon", "Tue", "Wed", "Thu", "Fri", "Sat", "Sun"}[day%7]
	}
	return fmt.Sprintf("%s %02d:00:00", date, hour)
}

func (m Maintainer) reloadUnattendedTimer(ctx context.Context) error {
	if _, err := m.command(ctx, 30*time.Second, "systemctl", "daemon-reload"); err != nil {
		return errors.New("rechargement de systemd impossible")
	}
	// Never start a stopped timer, the upgrade service or an APT operation.
	if _, err := m.command(ctx, 30*time.Second, "systemctl", "try-restart", "apt-daily-upgrade.timer"); err != nil {
		return errors.New("application du calendrier APT impossible")
	}
	return nil
}

func (m Maintainer) SetUnattendedFrequency(ctx context.Context, frequency string) error {
	if !ValidUnattendedFrequency(frequency) {
		return errors.New("fréquence des mises à jour automatiques invalide")
	}
	raw, err := m.command(ctx, 5*time.Second, "systemd-id128", "--app-specific=53f724be8c2e4ad08408567721826f3e", "machine-id")
	id, decodeErr := hex.DecodeString(strings.TrimSpace(string(raw)))
	if err != nil || decodeErr != nil || len(id) != 16 {
		return errors.New("calcul du créneau de mise à jour impossible")
	}
	data := fmt.Sprintf(`%s%s
[Timer]
OnCalendar=
OnCalendar=%s
RandomizedDelaySec=59min
FixedRandomDelay=yes
AccuracySec=1s
Persistent=yes
`, frequencyPrefix, frequency, unattendedCalendar(frequency, id))
	path := filepath.Join(m.Root, unattendedTimer)
	old, err := os.ReadFile(path)
	missing := errors.Is(err, os.ErrNotExist)
	if !missing && err != nil {
		return err
	}
	if string(old) == data {
		return nil
	}
	previous := m.updateTime(unattendedTimer)
	if err = atomicfile.Write(path, []byte(data), 0644); err != nil {
		return err
	}
	if err = m.reloadUnattendedTimer(ctx); err == nil {
		return nil
	}
	// Restore both the file and systemd's in-memory state on failure.
	var restoreErr error
	if missing {
		restoreErr = os.Remove(path)
	} else {
		restoreErr = atomicfile.Write(path, old, 0644)
		// The file timestamp also anchors the grace period for the new schedule.
		if restoreErr == nil && previous != nil {
			restoreErr = os.Chtimes(path, *previous, *previous)
		}
	}
	return errors.Join(err, restoreErr, m.reloadUnattendedTimer(context.WithoutCancel(ctx)))
}

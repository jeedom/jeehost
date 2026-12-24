package network

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jeedom/jeehost/internal/atomicfile"
	"github.com/jeedom/jeehost/internal/lock"
	"github.com/jeedom/jeehost/internal/tasks"
	"golang.org/x/sys/unix"
)

const wifiCheckInterval = 5 * time.Minute

type lunaRadio struct{ driver, id string }

var sdioID = regexp.MustCompile(`^mmc[0-9]+:[0-9a-f]{4}:[1-7]$`)

// The factory image and the Debian image use different drivers for the same
// SDIO chip. Never infer the board from the chip, a hostname or a wlan name.
func (m *Manager) lunaRadio() lunaRadio {
	if m.IsLuna == nil || !m.IsLuna() {
		return lunaRadio{}
	}
	var radio lunaRadio
	for _, driver := range []string{"rtl8821cs", "rtw88_8821cs"} {
		entries, err := os.ReadDir(m.path("/sys/bus/sdio/drivers/" + driver))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return lunaRadio{}
		}
		for _, entry := range entries {
			if sdioID.MatchString(entry.Name()) {
				if radio.id != "" {
					return lunaRadio{}
				}
				radio = lunaRadio{driver, entry.Name()}
			}
		}
	}
	return radio
}

func (r lunaRadio) powerFailure(message string) bool {
	if r.driver == "rtl8821cs" {
		return message == "PC is at rtl8821c_power_on" || strings.HasPrefix(message, "PC is at rtl8821c_power_on+")
	}
	msg, ok := strings.CutPrefix(message, r.driver+" "+r.id+": ")
	return ok && (msg == "mac power on failed" || msg == "failed to power on mac")
}

// Read the tail of this boot's kernel journal only. One failed power-on can
// produce several messages, so require a new failure on two successive polls.
func (m *Manager) lastWifiFailure(ctx context.Context, radio lunaRadio) (time.Duration, error) {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	raw, err := m.Run(ctx, "journalctl", "--dmesg", "--quiet", "--no-pager", "--lines=300", "--output=json", "--output-fields=MESSAGE")
	if err != nil {
		return 0, errors.New("lecture du journal noyau indisponible pour le Wi-Fi de la Luna")
	}
	var latest time.Duration
	for line := range strings.SplitSeq(raw, "\n") {
		var entry struct {
			Message string `json:"MESSAGE"`
			Usec    int64  `json:"__MONOTONIC_TIMESTAMP,string"`
		}
		if json.Unmarshal([]byte(line), &entry) == nil && radio.powerFailure(entry.Message) {
			latest = max(latest, time.Duration(entry.Usec)*time.Microsecond)
		}
	}
	return latest, nil
}

type lunaWifiMonitor struct {
	next  time.Time
	radio lunaRadio
	last  time.Duration
}

func (w *lunaWifiMonitor) tick(ctx context.Context, m *Manager) {
	now := m.Now()
	if now.Before(w.next) || ctx.Err() != nil {
		return
	}
	w.next = now.Add(wifiCheckInterval)
	previous, last := w.radio, w.last
	w.radio, w.last = m.lunaRadio(), 0
	if w.radio.id == "" || m.Blocked != nil && m.Blocked() {
		return
	}
	failure, err := m.lastWifiFailure(ctx, w.radio)
	if err != nil {
		m.wifiDiagnostic(err)
		return
	}
	var ts unix.Timespec
	if unix.ClockGettime(unix.CLOCK_MONOTONIC, &ts) != nil {
		return
	}
	uptime := time.Duration(ts.Nano())
	if failure == 0 || failure > uptime || uptime-failure > wifiCheckInterval {
		m.wifiDiagnostic(nil)
		return
	}
	w.last = failure
	if previous != w.radio || last == 0 || failure <= last || uptime-last > 2*wifiCheckInterval+time.Minute {
		return
	}
	m.startWifiRecovery(ctx, w.radio, uptime)
}

// A Wi-Fi warning must never block configuration or influence 4G failover.
func (m *Manager) wifiDiagnostic(err error) {
	message := ""
	if err != nil {
		message = err.Error()
	}
	m.mu.Lock()
	changed := message != m.wifiWarning
	m.wifiWarning = message
	m.mu.Unlock()
	if changed && message != "" && m.Diagnostic != nil {
		m.Diagnostic(message)
	}
}

func (m *Manager) radioInterfaces(r lunaRadio) []string {
	entries, err := os.ReadDir(m.path("/sys/bus/sdio/drivers/" + r.driver + "/" + r.id + "/net"))
	if err != nil {
		return nil
	}
	var names []string
	for _, entry := range entries {
		if !interfacePattern.MatchString(entry.Name()) {
			return nil
		}
		names = append(names, entry.Name())
	}
	return names
}

// Protect APs, connections in progress and unmanaged interfaces as well as
// connected clients. A failed or incomplete inventory is never permission.
func (m *Manager) idleWifi(ctx context.Context, names []string) bool {
	enabled, err := m.nm(ctx, "radio", "wifi")
	if err != nil || enabled != "enabled" || len(names) == 0 {
		return false
	}
	for _, name := range names {
		state, err := m.radioDeviceState(ctx, name)
		if err != nil || (state != 20 && state != 30 && state != 120) || m.read("/sys/class/net/"+name+"/carrier") == "1" {
			return false
		}
	}
	return true
}

func (m *Manager) startWifiRecovery(ctx context.Context, radio lunaRadio, uptime time.Duration) {
	// /run survives service restarts but is cleared at boot, like the monotonic
	// clock. A wall clock adjustment on a box without RTC cannot reset the limit.
	path := filepath.Join(filepath.Dir(m.Tasks.LockPath), "luna-wifi.json")
	var attempts []time.Duration
	var names []string
	task, err := m.Tasks.StartWhen(ctx, "network-luna-wifi", func() (bool, error) {
		if radio.id == "" || ctx.Err() != nil || m.Blocked != nil && m.Blocked() || m.lunaRadio() != radio {
			return false, nil
		}
		check, cancel := context.WithTimeout(ctx, 8*time.Second)
		defer cancel()
		if m.BeforeChange != nil && m.BeforeChange(check) != nil {
			return false, nil
		}
		names = m.radioInterfaces(radio)
		if !m.idleWifi(check, names) {
			return false, nil
		}
		if err := atomicfile.ReadJSON(path, &attempts); err != nil && !errors.Is(err, os.ErrNotExist) {
			return false, errors.New("historique de récupération du Wi-Fi Luna illisible")
		}
		if !slices.IsSorted(attempts) || len(attempts) > 3 || len(attempts) > 0 && (attempts[0] < 0 || attempts[len(attempts)-1] > uptime) {
			return false, errors.New("historique de récupération du Wi-Fi Luna invalide")
		}
		attempts = slices.DeleteFunc(attempts, func(t time.Duration) bool { return uptime-t >= 24*time.Hour })
		if len(attempts) >= 3 {
			return false, errors.New("Le Wi-Fi de la Luna reste bloqué après trois essais en 24 h. Redémarrez la box.")
		}
		return len(attempts) == 0 || uptime-attempts[len(attempts)-1] >= time.Hour, nil
	}, func(ctx context.Context, p *tasks.Progress) error {
		if err := p.Step("Pilote Wi-Fi de la Luna bloqué, réinitialisation de la puce"); err != nil {
			return err
		}
		if ctx.Err() != nil || m.Blocked != nil && m.Blocked() || m.lunaRadio() != radio ||
			!slices.Equal(names, m.radioInterfaces(radio)) || !m.idleWifi(ctx, names) {
			return errors.New("état du Wi-Fi modifié, récupération annulée")
		}
		if err := atomicfile.WriteJSON(path, append(attempts, uptime)); err != nil {
			return errors.New("enregistrement de la tentative de récupération Wi-Fi impossible")
		}
		err := m.reloadWifi(ctx, radio, names)
		m.wifiDiagnostic(err)
		if err != nil {
			return err
		}
		return p.Step("Pilote Wi-Fi de la Luna rechargé")
	})
	if task.ID == "" && !errors.Is(err, lock.ErrBusy) {
		m.wifiDiagnostic(err)
	}
}

func (m *Manager) reloadWifi(ctx context.Context, radio lunaRadio, names []string) error {
	dir := m.path("/sys/bus/sdio/drivers/" + radio.driver)
	// Open bind first. Once detached, always reattach, even during shutdown.
	// Hotplug lets NM rediscover the radio without changing its managed flags.
	bind, err := os.OpenFile(filepath.Join(dir, "bind"), os.O_WRONLY, 0)
	if err != nil {
		return errors.New("réinitialisation du pilote Wi-Fi Luna indisponible")
	}
	defer bind.Close()
	unbind, err := os.OpenFile(filepath.Join(dir, "unbind"), os.O_WRONLY, 0)
	if err != nil {
		return errors.New("détachement du pilote Wi-Fi Luna indisponible")
	}
	defer unbind.Close()
	if err := ctx.Err(); err != nil {
		return err
	}
	if _, err := unbind.WriteString(radio.id + "\n"); err != nil {
		return errors.New("impossible de détacher la puce Wi-Fi de la Luna")
	}
	time.Sleep(3 * time.Second)
	var before unix.Timespec
	clockErr := unix.ClockGettime(unix.CLOCK_MONOTONIC, &before)
	if _, err := bind.WriteString(radio.id + "\n"); err != nil {
		return errors.New("puce Wi-Fi de la Luna non rattachée. Redémarrez la box.")
	}
	// Give NetworkManager time to autoconnect first, then retry only inactive
	// automatic profiles explicitly tied to this chip, never a generic profile.
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(20 * time.Second):
	}
	if m.lunaRadio() != radio || !slices.Equal(names, m.radioInterfaces(radio)) {
		return errors.New("interfaces Wi-Fi de la Luna non retrouvées. Redémarrez la box.")
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	profiles, err := m.wifiProfiles(ctx)
	if err != nil {
		return err
	}
	for _, profile := range profiles {
		if !profile.Auto || profile.Device != "" || !slices.Contains(names, profile.Interface) {
			continue
		}
		if !m.idleWifi(ctx, names) {
			break
		}
		if _, err := m.nm(ctx, "connection", "up", "uuid", profile.UUID, "ifname", profile.Interface); err == nil {
			break
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	after, err := m.lastWifiFailure(ctx, radio)
	if err != nil {
		return err
	}
	if clockErr == nil && after > time.Duration(before.Nano()) {
		return errors.New("le pilote Wi-Fi de la Luna reste en erreur après la réinitialisation")
	}
	return nil
}

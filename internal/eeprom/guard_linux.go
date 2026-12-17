package eeprom

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jeedom/jeehost/internal/atomicfile"
)

const updateUnit = "rpi-eeprom-update.service"
const guardPath = "run/systemd/system/rpi-eeprom-update.service"

// APT maintainer scripts can start a systemd unit, which does not inherit the
// apt-get environment. Keep a private runtime mask during preparation only.
// The durable intent lets the next check remove our mask after a process crash.
func (m *Manager) recoverGuard(ctx context.Context, r *Status) error {
	if !r.ServiceGuard {
		return nil
	}
	path := m.path(guardPath)
	target, err := os.Readlink(path)
	if errors.Is(err, os.ErrNotExist) {
		r.ServiceGuard = false
		return nil
	}
	if err != nil || target != "/dev/null" {
		return errors.New("protection temporaire EEPROM modifiée ; intervention requise")
	}
	if err = os.Remove(path); err != nil {
		return err
	}
	if _, err = m.command(ctx, 10*time.Second, "systemctl", "daemon-reload"); err != nil {
		return err
	}
	r.ServiceGuard = false
	return atomicfile.WriteJSON(m.StatePath, r)
}
func (m *Manager) serviceIdle(ctx context.Context) error {
	out, err := m.command(ctx, 10*time.Second, "systemctl", "show", "--property=ActiveState,SubState", updateUnit)
	if err != nil {
		return errors.New("état du service EEPROM impossible à vérifier")
	}
	values := map[string]string{}
	for _, line := range strings.Split(string(out), "\n") {
		key, value, ok := strings.Cut(line, "=")
		if ok {
			values[key] = value
		}
	}
	active, sub := values["ActiveState"], values["SubState"]
	if active == "inactive" && sub == "dead" || active == "failed" && sub == "failed" || active == "active" && sub == "exited" {
		return nil
	}
	return errors.New("outil système EEPROM en cours ou état inconnu")
}
func (m *Manager) serviceProtection(ctx context.Context) string {
	status, err := m.command(ctx, 10*time.Second, "systemctl", "is-enabled", updateUnit)
	mode := strings.TrimSpace(string(status))
	if mode == "masked" || mode == "masked-runtime" {
		return "service EEPROM masqué sur l'hôte ; protection conservée"
	}
	if mode == "" || err != nil && mode != "disabled" && mode != "not-found" {
		return "protection du service EEPROM impossible à vérifier"
	}
	if _, err = os.Lstat(m.path("etc/systemd/system/" + updateUnit)); !errors.Is(err, os.ErrNotExist) {
		return "unité EEPROM personnalisée ; masque temporaire non garanti"
	}
	if err = m.serviceIdle(ctx); err != nil {
		return err.Error()
	}
	return ""
}
func (m *Manager) guardService(ctx context.Context, r *Status) (func() error, error) {
	if reason := m.serviceProtection(ctx); reason != "" {
		return nil, errors.New(reason)
	}
	var err error

	path := m.path(guardPath)
	if _, err = os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		return nil, errors.New("configuration temporaire du service EEPROM déjà présente")
	}
	r.ServiceGuard = true
	if err = atomicfile.WriteJSON(m.StatePath, r); err != nil {
		return nil, err
	}
	if err = os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return nil, err
	}
	if err = os.Symlink("/dev/null", path); err != nil {
		r.ServiceGuard = false
		return nil, err
	}
	cleanup := func() error { return m.recoverGuard(context.WithoutCancel(ctx), r) }
	if _, err = m.command(ctx, 10*time.Second, "systemctl", "daemon-reload"); err != nil {
		return cleanup, err
	}
	return cleanup, m.serviceIdle(ctx)
}

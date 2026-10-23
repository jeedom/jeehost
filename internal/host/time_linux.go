package host

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/jeedom/jeego/internal/atomicfile"
)

type TimeStatus struct {
	CurrentTime  time.Time `json:"current_time"`
	Timezone     string    `json:"timezone"`
	Timezones    []string  `json:"timezones,omitempty"`
	Service      string    `json:"service,omitempty"`
	Enabled      bool      `json:"enabled"`
	Synchronized bool      `json:"synchronized"`
	Servers      []string  `json:"servers"`
	Server       string    `json:"server,omitempty"`
	Error        string    `json:"error,omitempty"`
}
type TimeRequest struct {
	Timezone string   `json:"timezone"`
	Servers  []string `json:"servers"`
}

var dnsName = regexp.MustCompile(`^[a-zA-Z0-9](?:[a-zA-Z0-9.-]*[a-zA-Z0-9])?\.?$`)

func (r TimeRequest) Validate() error {
	if r.Timezone == "" || len(r.Timezone) > 128 || strings.HasPrefix(r.Timezone, "/") || strings.Contains(r.Timezone, "..") || strings.ContainsAny(r.Timezone, "\x00\r\n\\") {
		return errors.New("fuseau horaire invalide")
	}
	if len(r.Servers) > 8 {
		return errors.New("maximum 8 serveurs NTP")
	}
	for _, s := range r.Servers {
		if len(s) > 253 || (net.ParseIP(s) == nil && !validDNSName(s)) {
			return errors.New("serveur NTP invalide : indiquez un nom DNS ou une IP, sans http:// ni chemin")
		}
	}
	return nil
}
func validDNSName(s string) bool {
	if !dnsName.MatchString(s) {
		return false
	}
	for _, label := range strings.Split(strings.TrimSuffix(s, "."), ".") {
		if len(label) == 0 || len(label) > 63 || strings.HasPrefix(label, "-") || strings.HasSuffix(label, "-") {
			return false
		}
	}
	return true
}

type timeService struct {
	unit, path string
	active     bool
}

var timeServices = []timeService{
	{unit: "systemd-timesyncd.service", path: "/etc/systemd/timesyncd.conf.d/90-jeego.conf"},
	{unit: "chrony.service", path: "/etc/chrony/chrony.conf"},
	{unit: "ntpsec.service", path: "/etc/ntpsec/ntp.conf"},
	{unit: "ntp.service", path: "/etc/ntp.conf"},
}

func properties(out []byte) map[string]string {
	v := map[string]string{}
	for _, line := range strings.Split(string(out), "\n") {
		k, x, ok := strings.Cut(line, "=")
		if ok {
			v[k] = x
		}
	}
	return v
}
func (c *Controller) timeService(ctx context.Context) (timeService, error) {
	out, err := c.command(ctx, "systemctl", "show", "--property=Id,LoadState,ActiveState", "--", timeServices[0].unit, timeServices[1].unit, timeServices[2].unit, timeServices[3].unit)
	if err != nil {
		return timeService{}, err
	}
	var loaded, active []timeService
	seen := map[string]bool{}
	for _, block := range strings.Split(strings.TrimSpace(string(out)), "\n\n") {
		p := properties([]byte(block))
		if p["LoadState"] != "loaded" || seen[p["Id"]] {
			continue
		}
		seen[p["Id"]] = true
		for _, s := range timeServices {
			if s.unit == p["Id"] {
				s.active = p["ActiveState"] == "active" || p["ActiveState"] == "activating"
				loaded = append(loaded, s)
				if s.active {
					active = append(active, s)
				}
			}
		}
	}
	if len(active) > 1 {
		return timeService{}, errors.New("plusieurs services NTP actifs ; conservez un seul service avant de configurer l’heure")
	}
	if len(active) == 1 {
		return active[0], nil
	}
	if len(loaded) > 0 {
		return loaded[0], nil
	}
	return timeService{}, errors.New("aucun service NTP installé : installez systemd-timesyncd, chrony ou ntpsec sur l’hôte")
}
func (c *Controller) TimeStatus(ctx context.Context) TimeStatus {
	r := TimeStatus{CurrentTime: time.Now().UTC(), Servers: []string{}}
	if err := c.check(); err != nil {
		r.Error = err.Error()
		return r
	}
	// timedatectl requires one property per option, including on Debian 11.
	// A comma-separated value silently matches no properties.
	out, err := c.command(ctx, "timedatectl", "show", "--property=Timezone", "--property=NTP", "--property=NTPSynchronized")
	if err != nil {
		r.Error = err.Error()
		return r
	}
	p := properties(out)
	r.Timezone = strings.TrimSpace(p["Timezone"])
	if r.Timezone == "" {
		r.Timezone = c.systemTimezone()
	}
	r.Synchronized = p["NTPSynchronized"] == "yes"
	s, err := c.timeService(ctx)
	if err != nil {
		r.Error = err.Error()
		return r
	}
	r.Service = s.unit
	r.Enabled = s.active
	if b, err := os.ReadFile(filepath.Join(c.Root, s.path)); err == nil {
		r.Servers = sourceServers(string(b), s.unit == "systemd-timesyncd.service")
	}
	if s.unit == "systemd-timesyncd.service" && s.active {
		if b, err := c.command(ctx, "timedatectl", "show-timesync", "--all"); err == nil {
			v := properties(b)
			r.Server = v["ServerName"]
			if r.Server == "" {
				r.Server = v["ServerAddress"]
			}
			r.Servers = strings.Fields(v["SystemNTPServers"])
		}
	}
	r.CurrentTime = time.Now().UTC()
	return r
}

// timedatectl can leave Timezone empty on older images, especially when
// /etc/localtime is a copied file instead of a zoneinfo symlink.
func (c *Controller) systemTimezone() string {
	if target, err := os.Readlink(filepath.Join(c.Root, "etc/localtime")); err == nil {
		if _, zone, ok := strings.Cut(target, "zoneinfo/"); ok && (TimeRequest{Timezone: zone}).Validate() == nil {
			return zone
		}
	}
	if b, err := os.ReadFile(filepath.Join(c.Root, "etc/timezone")); err == nil {
		if zone := strings.TrimSpace(string(b)); (TimeRequest{Timezone: zone}).Validate() == nil {
			return zone
		}
	}
	// Recognize UTC even without /etc/timezone. Other copied zones cannot be
	// named reliably, so leave them unknown for the user to choose explicitly.
	local, err := os.ReadFile(filepath.Join(c.Root, "etc/localtime"))
	if err == nil && len(local) > 0 {
		for _, zone := range []string{"Etc/UTC", "UTC"} {
			if b, err := os.ReadFile(filepath.Join(c.Root, "usr/share/zoneinfo", zone)); err == nil && bytes.Equal(local, b) {
				return zone
			}
		}
	}
	return ""
}

func sourceServers(b string, timesyncd bool) []string {
	result := []string{}
	inTime := false
	for _, line := range strings.Split(b, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "[") {
			inTime = line == "[Time]"
			continue
		}
		if timesyncd {
			if inTime && strings.HasPrefix(line, "NTP=") {
				v := strings.TrimSpace(strings.TrimPrefix(line, "NTP="))
				if v == "" {
					result = []string{}
				} else {
					result = append(result, strings.Fields(v)...)
				}
			}
			continue
		}
		f := strings.Fields(line)
		if len(f) > 1 && (f[0] == "server" || f[0] == "pool" || f[0] == "peer") {
			result = append(result, f[1])
		}
	}
	return result
}
func (c *Controller) Timezones(ctx context.Context) ([]string, error) {
	out, err := c.command(ctx, "timedatectl", "list-timezones")
	if err != nil {
		return nil, err
	}
	return strings.Fields(string(out)), nil
}
func (c *Controller) ConfigureTime(ctx context.Context, r TimeRequest) error {
	if err := r.Validate(); err != nil {
		return err
	}
	if err := c.check(); err != nil {
		return err
	}
	zones, err := c.Timezones(ctx)
	if err != nil {
		return err
	}
	found := r.Timezone == "UTC"
	for _, z := range zones {
		if z == r.Timezone {
			found = true
			break
		}
	}
	if !found {
		return errors.New("fuseau horaire absent de la base système")
	}
	s, err := c.timeService(ctx)
	if err != nil {
		return err
	}
	path := filepath.Join(c.Root, s.path)
	mode := os.FileMode(0644)
	if info, e := os.Lstat(path); e == nil {
		if !info.Mode().IsRegular() {
			return errors.New("configuration NTP non régulière ; modification refusée")
		}
		mode = info.Mode().Perm()
	} else if !errors.Is(e, os.ErrNotExist) {
		return e
	}
	old, readErr := os.ReadFile(path)
	if readErr != nil && !errors.Is(readErr, os.ErrNotExist) {
		return readErr
	}
	if s.unit != "systemd-timesyncd.service" && readErr != nil {
		return readErr
	}
	// Empty list restores system defaults for timesyncd. Other daemons need an
	// explicit source, because their existing server/pool lines are replaced.
	if len(r.Servers) == 0 && s.unit != "systemd-timesyncd.service" {
		return errors.New("indiquez au moins un serveur NTP")
	}
	content := "# Serveurs NTP configurés par Jeego\n[Time]\nNTP=\nNTP=" + strings.Join(r.Servers, " ") + "\n"
	if s.unit != "systemd-timesyncd.service" {
		var keep []string
		for _, line := range strings.Split(strings.TrimSuffix(string(old), "\n"), "\n") {
			f := strings.Fields(line)
			if len(f) > 0 && (f[0] == "server" || f[0] == "pool" || f[0] == "peer") {
				continue
			}
			keep = append(keep, line)
		}
		for _, server := range r.Servers {
			keep = append(keep, "server "+server+" iburst")
		}
		content = strings.Join(keep, "\n") + "\n"
	}
	if len(r.Servers) == 0 && s.unit == "systemd-timesyncd.service" {
		if err = os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	} else {
		if err = os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			return err
		}
		if err = atomicfile.Write(path, []byte(content), mode); err != nil {
			return err
		}
	}
	// Restart before changing the timezone; restore the file on daemon failure.
	if _, err = c.command(ctx, "systemctl", "enable", "--now", s.unit); err == nil {
		_, err = c.command(ctx, "systemctl", "restart", s.unit)
	}
	if err != nil {
		restoreErr := func() error {
			if errors.Is(readErr, os.ErrNotExist) {
				if e := os.Remove(path); e != nil && !errors.Is(e, os.ErrNotExist) {
					return e
				}
				return nil
			}
			return atomicfile.Write(path, old, mode)
		}()
		recoverCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, restartErr := c.command(recoverCtx, "systemctl", "restart", s.unit)
		return errors.Join(err, restoreErr, restartErr)
	}
	if _, err = c.command(ctx, "timedatectl", "set-timezone", r.Timezone); err != nil {
		return fmt.Errorf("NTP configuré, mais changement de fuseau en échec : %w", err)
	}
	return nil
}

func (c *Controller) SyncTime(ctx context.Context) (err error) {
	if err := c.check(); err != nil {
		return err
	}
	s, err := c.timeService(ctx)
	if err != nil {
		return err
	}
	if !s.active {
		return errors.New("service NTP arrêté ; enregistrez la configuration pour l’activer")
	}
	switch s.unit {
	case "systemd-timesyncd.service":
		marker := filepath.Join(c.Root, "run/systemd/timesync/synchronized")
		before, _ := os.Stat(marker)
		if _, err = c.command(ctx, "systemctl", "restart", s.unit); err != nil {
			return err
		}
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			if after, e := os.Stat(marker); e == nil && (before == nil || !after.ModTime().Equal(before.ModTime())) {
				return nil
			}
			select {
			case <-ctx.Done():
				return errors.New("aucune nouvelle synchronisation NTP confirmée dans le délai ; vérifiez le serveur et l’accès UDP 123")
			case <-ticker.C:
			}
		}
	case "chrony.service":
		previous, e := c.chronyReference(ctx)
		if e != nil {
			return e
		}
		if _, err = c.command(ctx, "chronyc", "makestep", "0.1", "1"); err != nil {
			return err
		}
		if _, err = c.command(ctx, "chronyc", "burst", "4/4"); err != nil {
			return err
		}
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			current, e := c.chronyReference(ctx)
			if e == nil && current != "0" && current != previous {
				break
			}
			select {
			case <-ctx.Done():
				return errors.New("aucune nouvelle mesure NTP reçue de chrony ; vérifiez le serveur et l’accès UDP 123")
			case <-ticker.C:
			}
		}
		// waitsync has its own bounded wait. Keep the parent deadline, rather than
		// the short timeout used for ordinary status commands.
		_, err = c.Run(ctx, "chronyc", "waitsync", "30", "0.1", "0", "1")
		return err
	default:
		if _, err = c.command(ctx, "systemctl", "stop", s.unit); err != nil {
			return err
		}
		// Always restart the daemon, including after cancellation or an offline peer.
		defer func() {
			recoverCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			_, restartErr := c.command(recoverCtx, "systemctl", "start", s.unit)
			err = errors.Join(err, restartErr)
		}()
		_, err = c.Run(ctx, "ntpd", "-gq", "-c", s.path)
		return err
	}
}

func (c *Controller) chronyReference(ctx context.Context) (string, error) {
	out, err := c.command(ctx, "chronyc", "-c", "tracking")
	if err != nil {
		return "", err
	}
	fields := strings.Split(strings.TrimSpace(string(out)), ",")
	if len(fields) < 4 {
		return "", errors.New("réponse chrony non reconnue")
	}
	return fields[3], nil
}

package host

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jeedom/jeehost/internal/atomicfile"
)

type TimeStatus struct {
	ChronyInstalled bool      `json:"chrony_installed"`
	NeedsSetup      bool      `json:"needs_setup"`
	OtherServices   []string  `json:"other_services,omitempty"`
	CurrentTime     time.Time `json:"current_time"`
	Timezone        string    `json:"timezone"`
	Timezones       []string  `json:"timezones,omitempty"`
	Service         string    `json:"service,omitempty"`
	Enabled         bool      `json:"enabled"`
	Synchronized    bool      `json:"synchronized"`
	Servers         []string  `json:"servers"`
	Server          string    `json:"server,omitempty"`
	Error           string    `json:"error,omitempty"`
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

const chronyUnit = "chrony.service"
const chronyConfig = "/etc/chrony/chrony.conf"

var timeUnits = []string{chronyUnit, "systemd-timesyncd.service", "ntpsec.service", "ntp.service", "openntpd.service", "ntpd-rs.service"}

type timeService struct {
	unit                                      string
	active, running, enabled, runtime, masked bool
}

func (c *Controller) timeServices(ctx context.Context) ([]timeService, error) {
	args := append([]string{"show", "--property=Id,LoadState,ActiveState,UnitFileState", "--"}, timeUnits...)
	out, err := c.command(ctx, "systemctl", args...)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(string(out)) == "" {
		return nil, errors.New("inventaire des services de temps indisponible")
	}
	services := []timeService{}
	seen := map[string]bool{}
	for _, block := range strings.Split(strings.TrimSpace(string(out)), "\n\n") {
		p := properties([]byte(block))
		id := p["Id"]
		known := false
		for _, unit := range timeUnits {
			known = known || id == unit
		}
		if !known || p["LoadState"] == "" {
			return nil, errors.New("inventaire des services de temps incomplet")
		}
		if p["LoadState"] == "not-found" || seen[id] {
			continue
		}
		if p["LoadState"] != "loaded" && p["LoadState"] != "masked" {
			return nil, fmt.Errorf("service de temps %s illisible", id)
		}
		if p["ActiveState"] == "" {
			return nil, errors.New("état d’un service de temps inconnu")
		}
		seen[id] = true
		services = append(services, timeService{unit: id,
			active:  p["ActiveState"] == "active",
			running: p["ActiveState"] != "inactive" && p["ActiveState"] != "failed",
			enabled: p["UnitFileState"] == "enabled", runtime: p["UnitFileState"] == "enabled-runtime", masked: p["LoadState"] == "masked"})
	}
	return services, nil
}

func chronyState(services []timeService) (chrony timeService, installed bool, others []string) {
	for _, s := range services {
		if s.unit == chronyUnit {
			chrony, installed = s, true
		} else if s.running || s.enabled || s.runtime {
			others = append(others, s.unit)
		}
	}
	return
}

func (c *Controller) requireChrony(ctx context.Context) error {
	services, err := c.timeServices(ctx)
	if err != nil {
		return err
	}
	s, installed, others := chronyState(services)
	if !installed {
		return errors.New("installez Chrony depuis Date et heure")
	}
	if !s.active || !s.enabled || len(others) != 0 {
		return errors.New("activez Chrony depuis Date et heure pour désactiver les autres services de temps")
	}
	return nil
}

// SetupChrony is called only after an explicit UI action, never during a read.
func (c *Controller) SetupChrony(ctx context.Context) error {
	if err := c.check(); err != nil {
		return err
	}
	services, err := c.timeServices(ctx)
	if err != nil {
		return err
	}
	s, installed, _ := chronyState(services)
	if !installed {
		return errors.New("Chrony n’est pas installé")
	}
	path := filepath.Join(c.Root, chronyConfig)
	if info, err := os.Lstat(path); err != nil || !info.Mode().IsRegular() {
		return errors.New("configuration Chrony absente ou non régulière")
	}
	// Validate before stopping any existing time source.
	if _, err := c.command(ctx, "chronyd", "-p", "-f", path); err != nil {
		return err
	}
	if s.masked {
		if _, err := c.command(ctx, "systemctl", "unmask", chronyUnit); err != nil {
			return err
		}
		if _, err := c.command(ctx, "systemctl", "unmask", "--runtime", chronyUnit); err != nil {
			return err
		}
	}
	for _, other := range services {
		if other.unit == chronyUnit || !other.running && !other.enabled && !other.runtime {
			continue
		}
		if _, err := c.command(ctx, "systemctl", "disable", "--now", "--", other.unit); err != nil {
			return err
		}
		// Runtime enablement is independent of persistent enablement.
		if _, err := c.command(ctx, "systemctl", "disable", "--runtime", "--", other.unit); err != nil {
			return err
		}
	}
	if _, err := c.command(ctx, "systemctl", "enable", "--now", chronyUnit); err != nil {
		return err
	}
	return c.requireChrony(ctx)
}

func (c *Controller) TimeStatus(ctx context.Context) TimeStatus {
	r := TimeStatus{CurrentTime: time.Now().UTC(), Servers: []string{}, NeedsSetup: true}
	if err := c.check(); err != nil {
		r.Error = err.Error()
		return r
	}
	out, err := c.command(ctx, "timedatectl", "show", "--property=Timezone")
	if err != nil {
		r.Error = err.Error()
		return r
	}
	r.Timezone = strings.TrimSpace(properties(out)["Timezone"])
	if r.Timezone == "" {
		r.Timezone = c.systemTimezone()
	}
	services, err := c.timeServices(ctx)
	if err != nil {
		r.Error = err.Error()
		return r
	}
	s, installed, others := chronyState(services)
	r.ChronyInstalled, r.OtherServices = installed, others
	r.NeedsSetup = !installed || !s.active || !s.enabled || len(others) != 0
	if !installed {
		return r
	}
	r.Service, r.Enabled = chronyUnit, s.active && len(others) == 0
	if b, err := os.ReadFile(filepath.Join(c.Root, chronyConfig)); err == nil {
		r.Servers = sourceServers(string(b))
	}
	if !r.NeedsSetup {
		tracking, err := c.chronyTracking(ctx)
		if err != nil {
			r.Error = err.Error()
			return r
		}
		// waitsync with one try is a read-only check, without waiting or DNS.
		_, err = c.command(ctx, "chronyc", "waitsync", "1")
		r.Synchronized = err == nil && tracking.reference > 0
		if r.Synchronized {
			r.Server = tracking.server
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

func sourceServers(b string) []string {
	result := []string{}
	for _, line := range strings.Split(b, "\n") {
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
	if len(r.Servers) == 0 {
		return errors.New("indiquez au moins un serveur NTP")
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
		found = found || z == r.Timezone
	}
	if !found {
		return errors.New("fuseau horaire absent de la base système")
	}
	if err := c.requireChrony(ctx); err != nil {
		return err
	}
	path := filepath.Join(c.Root, chronyConfig)
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("configuration Chrony non régulière ; modification refusée")
	}
	old, err := os.ReadFile(path)
	if err != nil {
		return err
	}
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
	if err = atomicfile.Write(path, []byte(strings.Join(keep, "\n")+"\n"), info.Mode().Perm()); err != nil {
		return err
	}
	if _, err = c.command(ctx, "chronyd", "-p", "-f", path); err == nil {
		_, err = c.command(ctx, "systemctl", "restart", chronyUnit)
	}
	if err != nil {
		restoreErr := atomicfile.Write(path, old, info.Mode().Perm())
		recoverCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, restartErr := c.command(recoverCtx, "systemctl", "restart", chronyUnit)
		return errors.Join(err, restoreErr, restartErr)
	}
	if _, err = c.command(ctx, "timedatectl", "set-timezone", r.Timezone); err != nil {
		return fmt.Errorf("Chrony configuré, mais changement de fuseau en échec : %w", err)
	}
	return nil
}

func (c *Controller) SyncTime(ctx context.Context) error {
	if err := c.check(); err != nil {
		return err
	}
	if err := c.requireChrony(ctx); err != nil {
		return err
	}
	previous, err := c.chronyTracking(ctx)
	if err != nil {
		return err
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
		current, err := c.chronyTracking(ctx)
		if err == nil && current.reference > 0 && current.reference != previous.reference {
			break
		}
		select {
		case <-ctx.Done():
			return errors.New("aucune nouvelle mesure NTP reçue de Chrony ; vérifiez le serveur et l’accès UDP 123")
		case <-ticker.C:
		}
	}
	// Keep the task deadline rather than the short command timeout.
	_, err = c.Run(ctx, "chronyc", "waitsync", "30", "0.1", "0", "1")
	return err
}

type chronyTracking struct {
	reference float64
	server    string
}

func (c *Controller) chronyTracking(ctx context.Context) (chronyTracking, error) {
	out, err := c.command(ctx, "chronyc", "-c", "tracking")
	if err != nil {
		return chronyTracking{}, err
	}
	fields := strings.Split(strings.TrimSpace(string(out)), ",")
	if len(fields) < 4 {
		return chronyTracking{}, errors.New("réponse Chrony non reconnue")
	}
	reference, err := strconv.ParseFloat(fields[3], 64)
	if err != nil || reference < 0 || math.IsNaN(reference) || math.IsInf(reference, 0) {
		return chronyTracking{}, errors.New("date de mesure Chrony invalide")
	}
	return chronyTracking{reference: reference, server: fields[1]}, nil
}

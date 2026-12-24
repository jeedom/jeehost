package network

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jeedom/jeehost/internal/lock"
	"github.com/jeedom/jeehost/internal/nmutil"
	"github.com/jeedom/jeehost/internal/tasks"
)

type PriorityReport struct {
	Selected       string    `json:"selected,omitempty"`
	Online         bool      `json:"online"`
	ChecksDisabled bool      `json:"checks_disabled"`
	CheckedAt      time.Time `json:"checked_at,omitzero"`
	Error          string    `json:"error,omitempty"`
}
type uplinkHealth struct {
	Failures     int
	Failed       bool
	HealthySince time.Time
	LastSeen     time.Time
}
type uplink struct {
	Name, UUID string
	Generation string
	Wifi       bool
	DNS        []string
	Metric     int
	Priorities uplinkPriorities
	Online     bool
}

func (m *Manager) PriorityStatus() *PriorityReport {
	m.uplinkMu.Lock()
	defer m.uplinkMu.Unlock()
	r := m.priority
	enabled, err := m.InternetCheckEnabled()
	if err != nil {
		return &PriorityReport{Error: err.Error()}
	}
	if !enabled {
		r.ChecksDisabled = true
		r.Online = false
	}
	return &r
}

// The cellular controller consumes the same bound tests as Ethernet/Wi-Fi.
// A stale or incomplete inventory must never promote a metered connection.
func (m *Manager) PrimaryInternet(context.Context) (bool, error) {
	r := m.PriorityStatus()
	if r.Error != "" {
		return false, errors.New(r.Error)
	}
	if r.ChecksDisabled {
		return false, errors.New("contrôle Internet désactivé")
	}
	age := m.Now().Sub(r.CheckedAt)
	if r.CheckedAt.IsZero() || age < 0 || age > time.Minute {
		return false, errors.New("surveillance Ethernet/Wi-Fi en attente")
	}
	return r.Online, nil
}

// PrimaryRoute checks for a default route on Ethernet or client Wi-Fi without
// probing the Internet. Hotspots and local-only interfaces are excluded.
func (m *Manager) PrimaryRoute(ctx context.Context) (bool, error) {
	links, err := m.uplinkInventory(ctx, false)
	return len(links) > 0, err
}

func (m *Manager) priorityFailure(revision uint64, err error) {
	m.uplinkMu.Lock()
	if revision != m.uplinkRevision {
		m.uplinkMu.Unlock()
		return
	}
	changed := m.priority.Error != err.Error()
	m.priority.Error = err.Error()
	m.uplinkMu.Unlock()
	if changed && m.Diagnostic != nil {
		m.Diagnostic(err.Error())
	}
}

func (m *Manager) probeAllowed(name string) error {
	return nmutil.CheckReversePathFilter(m.path, name)
}

func (m *Manager) defaultMetric(ctx context.Context, name string) (int, error) {
	raw, err := m.Run(ctx, "ip", "-j", "-4", "route", "show", "default", "dev", name)
	if err != nil {
		return 0, err
	}
	var routes []struct {
		Metric int `json:"metric"`
	}
	if json.Unmarshal([]byte(raw), &routes) != nil {
		return 0, errors.New("routes Internet indéterminées")
	}
	if len(routes) == 0 {
		return -1, nil
	}
	if len(routes) != 1 || routes[0].Metric < 0 || routes[0].Metric >= 60000 {
		return 0, errors.New("routage Internet personnalisé incompatible avec la priorité automatique")
	}
	return routes[0].Metric, nil
}

func (m *Manager) uplinkInventory(ctx context.Context, checkInternet bool) ([]uplink, error) {
	entries, err := os.ReadDir(m.path("/sys/class/net"))
	if err != nil {
		return nil, err
	}
	result := []uplink{}
	for _, entry := range entries {
		name := entry.Name()
		if !m.supportedInterface(name) {
			continue
		}
		v, err := m.nmDevice(ctx, name)
		if err != nil {
			return nil, errors.New("inventaire NetworkManager indisponible")
		}
		kind := v["GENERAL.TYPE"]
		if kind != "ethernet" && kind != "wifi" {
			continue
		}
		if !strings.HasPrefix(v["GENERAL.STATE"], "100") {
			continue
		}
		id := v["GENERAL.CON-UUID"]
		if !uuidPattern.MatchString(id) {
			return nil, errors.New("profil Internet indéterminé")
		}
		fields := "ipv4.method,ipv4.routes,ipv4.routing-rules,ipv6.routes,ipv6.routing-rules"
		if kind == "wifi" {
			fields += ",802-11-wireless.mode"
		}
		profile, err := m.nmProfile(ctx, id, fields)
		if err != nil {
			return nil, err
		}
		method := profile["ipv4.method"]
		if method == "shared" || method == "disabled" || method == "link-local" {
			continue
		}
		if kind == "wifi" {
			if profile["802-11-wireless.mode"] == "ap" {
				continue
			}
		}
		metric, err := m.defaultMetric(ctx, name)
		if err != nil {
			return nil, err
		}
		if metric < 0 {
			continue
		} // LAN-only links are never made Internet gateways.
		for _, family := range []string{"ipv4", "ipv6"} {
			for _, setting := range []string{"routes", "routing-rules"} {
				value := profile[family+"."+setting]
				if value != "" && value != "--" {
					return nil, errors.New("routes personnalisées : priorité automatique suspendue")
				}
			}
		}
		if checkInternet {
			if err := m.probeAllowed(name); err != nil {
				return nil, err
			}
		}
		priorities, err := m.appliedPriorities(ctx, v["GENERAL.DBUS-PATH"], id)
		if err != nil {
			return nil, err
		}
		result = append(result, uplink{Name: name, UUID: id, Generation: v["GENERAL.CON-PATH"], Wifi: kind == "wifi", DNS: dnsAddresses(v["IP4.DNS"], true), Metric: metric, Priorities: priorities})
		if len(result) > 16 {
			return nil, errors.New("trop de connexions Internet")
		}
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].Wifi != result[j].Wifi {
			return !result[i].Wifi
		}
		return result[i].Name < result[j].Name
	})
	return result, nil
}

// Runtime metrics leave saved profiles untouched. They are recomputed after
// reconnect/reboot, and never disconnect a LAN interface to select an uplink.
func (m *Manager) TickUplinks(ctx context.Context) {
	if ctx.Err() != nil || m.Blocked != nil && m.Blocked() {
		return
	}
	serviceCtx := ctx
	ctx, cancel := context.WithTimeout(ctx, 18*time.Second)
	defer cancel()
	m.uplinkMu.Lock()
	enabled, err := m.InternetCheckEnabled()
	revision := m.uplinkRevision
	m.cancelUplinkCheck = cancel
	m.uplinkMu.Unlock()
	defer func() {
		m.uplinkMu.Lock()
		if revision == m.uplinkRevision {
			m.cancelUplinkCheck = nil
		}
		m.uplinkMu.Unlock()
	}()
	if err != nil {
		m.priorityFailure(revision, err)
		return
	}
	links, err := m.uplinkInventory(ctx, enabled)
	if err != nil {
		m.priorityFailure(revision, err)
		return
	}
	if enabled {
		var wg sync.WaitGroup
		for i := range links {
			wg.Add(1)
			go func(i int) { defer wg.Done(); links[i].Online = m.Probe(ctx, links[i].Name, links[i].DNS) }(i)
		}
		wg.Wait()
	}
	if ctx.Err() != nil {
		m.priorityFailure(revision, errors.New("contrôles Internet interrompus"))
		return
	}
	now := m.Now()
	m.uplinkMu.Lock()
	if revision != m.uplinkRevision {
		m.uplinkMu.Unlock()
		return
	}
	previous := m.uplinks
	if previous == nil {
		previous = map[string]uplinkHealth{}
	}
	present := map[string]bool{}
	for _, link := range links {
		present[link.Name+"/"+link.UUID] = true
	}
	for key, h := range previous {
		if !present[key] {
			h.Failed = true
			h.Failures = 3
			h.HealthySince = time.Time{}
			previous[key] = h
			if now.Sub(h.LastSeen) > time.Hour || len(previous) > 128 {
				delete(previous, key)
			}
		}
	}
	m.uplinks = previous
	r := PriorityReport{CheckedAt: now, Error: m.priority.Error}
	type change struct {
		link   uplink
		metric int
	}
	changes := []change{}
	for _, link := range links {
		key := link.Name + "/" + link.UUID
		h := previous[key]
		if !enabled {
			h = uplinkHealth{}
		} else if link.Online {
			h.Failures = 0
			if h.HealthySince.IsZero() {
				h.HealthySince = now
			}
			if now.Sub(h.HealthySince) >= 2*time.Minute {
				h.Failed = false
			}
			r.Online = true
		} else {
			h.Failures++
			h.HealthySince = time.Time{}
			if h.Failures >= 3 {
				h.Failed = true
			}
		}
		h.LastSeen = now
		m.uplinks[key] = h
		metric := 100
		if link.Wifi {
			metric = 600
		}
		if h.Failed {
			metric += 20000
		} else if r.Selected == "" {
			r.Selected = link.Name
		}
		if link.Metric != metric || !link.Priorities.matches(metric) {
			changes = append(changes, change{link, metric})
		}
	}
	m.priority = r
	m.uplinkMu.Unlock()
	if m.BeforeChange != nil && len(changes) > 0 {
		if err := m.BeforeChange(ctx); err != nil {
			m.priorityFailure(revision, err)
			return
		}
	}
	m.uplinkMu.Lock()
	if revision != m.uplinkRevision {
		m.uplinkMu.Unlock()
		return
	}
	m.priority.Error = ""
	m.uplinkMu.Unlock()
	if len(changes) == 0 {
		return
	}
	// Use the service context, not the short-lived probe budget.
	_, err = m.Tasks.StartWhen(serviceCtx, "network-priority", func() (bool, error) {
		m.uplinkMu.Lock()
		current := revision == m.uplinkRevision
		m.uplinkMu.Unlock()
		return current && (m.Blocked == nil || !m.Blocked()) && m.Now().Sub(now) < time.Minute, nil
	}, func(taskCtx context.Context, p *tasks.Progress) (resultErr error) {
		defer func() {
			if resultErr != nil {
				m.priorityFailure(revision, errors.New("application des priorités réseau en échec ; nouveau contrôle nécessaire"))
			}
		}()
		if m.BeforeChange != nil {
			if err := m.BeforeChange(taskCtx); err != nil {
				return err
			}
		}
		// Re-read routing and connection generations under the mutation lock.
		// A reused UUID alone cannot identify a reconnect or an externally edited
		// profile since the probes were collected.
		current, err := m.uplinkInventory(taskCtx, enabled)
		if err != nil {
			return err
		}
		byName := map[string]uplink{}
		for _, link := range current {
			byName[link.Name] = link
		}
		for _, c := range changes {
			v, ok := byName[c.link.Name]
			if !ok || v.UUID != c.link.UUID || v.Generation != c.link.Generation {
				return errors.New("connexion modifiée pendant le choix de priorité ; nouveau contrôle nécessaire")
			}
		}
		for _, c := range changes {
			metric := strconv.Itoa(c.metric)
			if _, err = m.nm(taskCtx, "device", "modify", c.link.Name, "ipv4.route-metric", metric, "ipv6.route-metric", metric, "ipv4.dns-priority", metric, "ipv6.dns-priority", metric); err != nil {
				return err
			}
		}
		if !enabled {
			return p.Step("Priorités réseau appliquées : Ethernet, puis Wi-Fi")
		}
		return p.Step("Priorités Internet appliquées : Ethernet, puis Wi-Fi, puis secours 4G")
	})
	if err != nil && !errors.Is(err, lock.ErrBusy) {
		m.priorityFailure(revision, err)
	}
}

func (m *Manager) RunMonitor(ctx context.Context, cellularTick func(context.Context)) {
	ticker := time.NewTicker(20 * time.Second)
	defer ticker.Stop()
	var wifi lunaWifiMonitor
	for {
		m.TickUplinks(ctx)
		// Un seul inventaire des profils Wi-Fi par cycle, jamais conservé
		// d'un cycle à l'autre : les changements externes restent revérifiés.
		profiles := m.cycleWifiProfiles()
		m.reconcileHotspotRadio(ctx, profiles)
		m.reconcileHotspot(ctx, profiles)
		cellularTick(ctx)
		if m.IsLuna != nil {
			wifi.tick(ctx, m, wifiUptime())
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

package network

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/jeedom/jeehost/internal/nmutil"
)

func (m *Manager) setupPlan(ctx context.Context, units map[string]unitState, installed, allocate bool) (*setupState, error) {
	s := &setupState{Schema: 1, Phase: "preparing", InstalledBefore: installed, NM: units[nmUnit], Units: []unitState{}, Profiles: []importedProfile{}, Expected: []expectedLink{}, Files: []setupFile{}, Sources: []sourceRevision{}}
	names := append([]string{}, legacyUnits...)
	for name := range units {
		if setupUnitAllowed(name) && strings.Contains(name, "@") && !strings.Contains(name, "@.") {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	for _, name := range names {
		u := units[name]
		if u.Name == "" {
			u = unitState{Name: name, Load: "not-found", Active: "inactive"}
		}
		s.Units = append(s.Units, u)
		s.Reboot = s.Reboot || unitRunning(u)
	}
	entries, err := os.ReadDir(m.path("/sys/class/net"))
	if err != nil {
		return nil, errors.New("interfaces réseau indisponibles")
	}
	physical := map[string]bool{}
	owned := map[string]bool{}
	persistent := map[string]string{}
	if unitRunning(s.NM) {
		persistent, err = m.setupPersistentProfiles(ctx)
		if err != nil {
			return nil, err
		}
	}
	active := map[string]bool{}
	active4, active6 := map[string]bool{}, map[string]bool{}
	for _, e := range entries {
		name := e.Name()
		if !m.supportedInterface(name) {
			index := m.read("/sys/class/net/" + name + "/ifindex")
			state := parseEnvironment(m.read("/run/systemd/netif/links/" + index))
			if name != "lo" && state["NETWORK_FILE"] != "" && state["SETUP_STATE"] != "unmanaged" {
				return nil, errors.New("interface virtuelle/bridge/bond géré par networkd : migration automatique refusée")
			}
			continue
		}
		if strings.HasPrefix(name, "wwan") || strings.Contains(m.read("/sys/class/net/"+name+"/uevent"), "DEVTYPE=wwan") {
			continue
		}
		physical[name] = true
		addresses, e := m.Addresses(name)
		if e != nil {
			return nil, fmt.Errorf("adresses de %s indisponibles", name)
		}
		for _, a := range addresses {
			p, e := netip.ParsePrefix(a)
			if e == nil && p.Addr().IsGlobalUnicast() {
				active[name] = true
				if p.Addr().Is4() {
					active4[name] = true
				} else {
					active6[name] = true
				}
			}
		}
		v, e := m.nmDevice(ctx, name)
		if e == nil && v["GENERAL.STATE"] != "" && !strings.HasPrefix(v["GENERAL.STATE"], "10 ") && v["GENERAL.STATE"] != "10" {
			owned[name], err = m.setupHasPersistentProfile(ctx, name, v["GENERAL.CON-UUID"], persistent)
			if err != nil {
				return nil, err
			}
			if owned[name] && active[name] {
				id := v["GENERAL.CON-UUID"]
				if !uuidPattern.MatchString(id) {
					return nil, fmt.Errorf("profil NetworkManager actif de %s indéterminé", name)
				}
				s.Expected = append(s.Expected, expectedLink{Name: name, UUID: id, Required: true, Require4: active4[name], Require6: active6[name]})
			}
		} else if active[name] {
			s.Reboot = true
		}
	}
	if len(physical) > 32 {
		return nil, errors.New("trop d’interfaces pour une migration automatique")
	}
	allOwned := len(physical) > 0
	for name := range physical {
		allOwned = allOwned && owned[name]
	}
	profiles := map[string]*importedProfile{}
	if !allOwned {
		if _, e := os.Stat(m.path("/etc/network/interfaces")); e == nil {
			paths, e := m.ifupFiles()
			if e != nil {
				return nil, e
			}
			var text strings.Builder
			for _, path := range paths {
				data, e := m.sourceFile(path)
				if e != nil {
					return nil, e
				}
				text.WriteString(data)
				text.WriteByte('\n')
				s.Sources = append(s.Sources, sourceRevision{Path: path, Hash: digest([]byte(data))})
			}
			profiles, err = parseIfupImport(text.String(), owned)
			if err != nil {
				return nil, err
			}
			for name := range profiles {
				if !physical[name] || m.wireless(name) {
					return nil, fmt.Errorf("configuration de %s non importable automatiquement (Wi-Fi ancien, interface absente ou virtuelle)", name)
				}
			}
		} else if !errors.Is(e, os.ErrNotExist) {
			return nil, e
		}
		for name := range physical {
			if owned[name] {
				continue
			}
			index := m.read("/sys/class/net/" + name + "/ifindex")
			link := parseEnvironment(m.read("/run/systemd/netif/links/" + index))
			path := link["NETWORK_FILE"]
			if path != "" && link["SETUP_STATE"] != "unmanaged" {
				if profiles[name] != nil {
					return nil, errors.New("plusieurs configurations source pour la même interface ; migration refusée")
				}
				if filepath.Clean(path) != path || (!strings.HasPrefix(path, "/etc/systemd/network/") && !strings.HasPrefix(path, "/run/systemd/network/") && !strings.HasPrefix(path, "/usr/lib/systemd/network/")) {
					return nil, errors.New("fichier networkd externe non importable")
				}
				for _, base := range []string{"/etc/systemd/network", "/run/systemd/network", "/usr/lib/systemd/network"} {
					files, _ := filepath.Glob(m.path(filepath.Join(base, filepath.Base(path)+".d", "*.conf")))
					if len(files) > 0 {
						return nil, errors.New("drop-ins networkd : migration automatique refusée")
					}
				}
				data, e := m.sourceFile(path)
				if e != nil {
					return nil, e
				}
				p, e := parseNetworkdImport(data, name)
				if e != nil {
					return nil, fmt.Errorf("Jeehost ne peut pas migrer automatiquement %s vers NetworkManager avec le fichier %s (%w). La configuration réseau actuelle est conservée.", name, path, e)
				}
				profiles[name] = &p
				s.Sources = append(s.Sources, sourceRevision{Path: path, Hash: digest([]byte(data))})
			}
			if profiles[name] == nil {
				if active[name] {
					return nil, fmt.Errorf("configuration active de %s non identifiée ; aucune désactivation effectuée", name)
				}
				if m.wireless(name) {
					continue
				}
				p := newImported(name)
				profiles[name] = &p
			}
		}
	}
	for name, p := range profiles {
		if m.read("/proc/sys/net/ipv6/conf/all/disable_ipv6") == "1" || m.read("/proc/sys/net/ipv6/conf/"+name+"/disable_ipv6") == "1" {
			p.IPv6 = importedIP{Method: "disabled", Metric: -1}
		}
		if p.IPv4.Method == "manual" && p.IPv4.Gateway != "" && len(p.IPv4.DNS)+len(p.IPv6.DNS) == 0 {
			for _, dns := range resolvconfServers(m.read("/etc/resolv.conf")) {
				a, e := netip.ParseAddr(dns)
				if e == nil && a.IsGlobalUnicast() {
					if a.Is4() {
						p.IPv4.DNS = append(p.IPv4.DNS, dns)
					} else {
						p.IPv6.DNS = append(p.IPv6.DNS, dns)
					}
				}
			}
			if len(p.IPv4.DNS)+len(p.IPv6.DNS) == 0 {
				if text, e := m.Run(ctx, "resolvectl", "dns", name); e == nil {
					_, v, _ := strings.Cut(text, ":")
					for _, d := range dnsAddresses(v, false) {
						a, _ := netip.ParseAddr(d)
						if a.IsGlobalUnicast() {
							if a.Is4() {
								p.IPv4.DNS = append(p.IPv4.DNS, d)
							} else {
								p.IPv6.DNS = append(p.IPv6.DNS, d)
							}
						}
					}
				}
			}
			if len(p.IPv4.DNS)+len(p.IPv6.DNS) == 0 {
				return nil, errors.New("DNS de la connexion statique indéterminés ; migration automatique refusée")
			}
		}
		if err := validateImported(*p); err != nil {
			return nil, fmt.Errorf("%s : %w", name, err)
		}
		p.Required = active[name]
		if allocate {
			p.UUID, err = nmutil.NewUUID()
			if err != nil {
				return nil, err
			}
		}
		s.Profiles = append(s.Profiles, *p)
		if allocate {
			s.Expected = append(s.Expected, expectedLink{Name: name, UUID: p.UUID, Required: p.Required, Require4: active4[name], Require6: active6[name], IPv4: p.IPv4.Addresses, IPv6: p.IPv6.Addresses})
		}
	}
	// Existing NM instances may still have the ifupdown plugin loaded.
	// Imported devices require a fresh start with the prepared keyfile config.
	if unitRunning(s.NM) && len(s.Profiles) > 0 {
		s.Reboot = true
	}
	sort.Slice(s.Profiles, func(i, j int) bool { return s.Profiles[i].Name < s.Profiles[j].Name })
	if allocate {
		s.ID, err = nmutil.NewUUID()
		if err != nil {
			return nil, err
		}
		s.BootID = m.read("/proc/sys/kernel/random/boot_id")
		if !uuidPattern.MatchString(s.BootID) {
			return nil, errors.New("identité de démarrage Linux indisponible")
		}
		if existing, e := m.fileImage(nmConfig); e != nil {
			return nil, e
		} else if existing.Kind != "absent" {
			old, e := m.loadSetup()
			if e != nil || old == nil || existing.Kind != "file" || string(existing.Data) != nmConfiguration {
				return nil, errors.New("configuration NetworkManager réservée déjà présente ; fichier conservé")
			}
		}
		s.Resolver, err = m.fileImage("/etc/resolv.conf")
		if err != nil {
			return nil, err
		}
	}
	return s, nil
}

func (m *Manager) SetupStatus(ctx context.Context) SetupReport {
	r := SetupReport{Phase: "unavailable", Conflicts: []string{}, Interfaces: []string{}}
	s, err := m.loadSetup()
	if err != nil {
		r.Reason = err.Error()
		return r
	}
	units, err := m.networkUnits(ctx)
	if err != nil {
		r.Reason = err.Error()
		return r
	}
	_, err = m.Run(ctx, "nmcli", "--version")
	r.Installed = err == nil
	r.Active = unitRunning(units[nmUnit]) && units[nmUnit].Active == "active"
	for name, u := range units {
		if setupUnitAllowed(name) && (unitRunning(u) || u.Load != "not-found" && u.Enabled != "masked") {
			r.Conflicts = append(r.Conflicts, name)
		}
	}
	sort.Strings(r.Conflicts)
	if s != nil && s.Phase != "complete" && s.Phase != "rolled-back" {
		r.Phase = s.Phase
		r.RebootRequired = s.Reboot
		r.CanInstall = s.Phase == "preparing"
		for _, p := range s.Profiles {
			r.Interfaces = append(r.Interfaces, p.Name)
		}
		switch s.Phase {
		case "preparing":
			r.Reason = "Préparation de NetworkManager à terminer."
		case "awaiting-reboot":
			r.PendingReboot = s.BootID == m.read("/proc/sys/kernel/random/boot_id")
			r.Reason = "NetworkManager est préparé ; redémarrez la machine pour appliquer la migration."
		case "verifying":
			r.Reason = "Vérification du réseau ; retour automatique en cas d’échec."
		case "rollback":
			r.Reason = "Rétablissement de la configuration réseau précédente."
		}
		if s.LastError != "" {
			r.Reason = s.LastError
		}
		return r
	}
	r.Ready = r.Installed && r.Active && units[nmUnit].Enabled == "enabled" && len(r.Conflicts) == 0
	if r.Ready {
		r.Phase = "ready"
		return r
	}
	plan, err := m.setupPlan(ctx, units, r.Installed, false)
	if err != nil {
		r.Reason = err.Error()
		return r
	}
	r.Phase = "required"
	r.CanInstall = true
	r.RebootRequired = plan.Reboot
	for _, p := range plan.Profiles {
		r.Interfaces = append(r.Interfaces, p.Name)
	}
	if !r.Installed {
		r.Reason = "Installez NetworkManager pour gérer le réseau dans Jeehost."
	} else if !r.Active {
		r.Reason = "Activez NetworkManager et désactivez les autres gestionnaires pour gérer le réseau."
	} else {
		r.Reason = "Les autres gestionnaires réseau doivent être désactivés pour éviter les conflits."
	}
	if s != nil && s.Phase == "rolled-back" && s.LastError != "" {
		r.Reason = s.LastError
	}
	return r
}

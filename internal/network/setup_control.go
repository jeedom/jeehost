package network

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/jeedom/jeehost/internal/tasks"
)

const nmConfiguration = "[main]\nplugins=keyfile\nno-auto-default=*\ndhcp=internal\ndns=default\nrc-manager=auto\nhostname-mode=none\n\n[device]\nwifi.backend=wpa_supplicant\n\n[ifupdown]\nmanaged=false\n"

func (m *Manager) InstallNetworkManagerWork() tasks.Work {
	return func(ctx context.Context, p *tasks.Progress) (resultErr error) {
		pending, err := m.PendingStatus()
		if err != nil {
			return err
		}
		if pending != nil {
			return errors.New("terminez le changement réseau en cours")
		}
		s, err := m.loadSetup()
		if err != nil {
			return err
		}
		if s == nil || s.Phase == "complete" || s.Phase == "rolled-back" {
			units, err := m.networkUnits(ctx)
			if err != nil {
				return err
			}
			_, e := m.Run(ctx, "nmcli", "--version")
			s, err = m.setupPlan(ctx, units, e == nil, true)
			if err != nil {
				return err
			}
			if err = m.saveSetup(s); err != nil {
				return err
			}
		}
		if s.Phase != "preparing" {
			return errors.New("migration préparée ; redémarrez pour la terminer")
		}
		if s.BootID != m.read("/proc/sys/kernel/random/boot_id") {
			return m.rollbackSetup(ctx, s, p, "migration interrompue par un redémarrage")
		}
		s.RetryAfter = m.setupClock().Add(time.Minute)
		defer func() {
			if resultErr != nil && s.Phase == "preparing" {
				s.LastError = resultErr.Error()
				s.RetryAfter = m.setupClock().Add(time.Minute)
				_ = m.saveSetup(s)
			}
		}()
		if err = m.verifySetupSources(s); err != nil {
			return err
		}
		if err = p.Step("Préparation de NetworkManager ; connexion actuelle conservée"); err != nil {
			return err
		}
		// A persistent mask also protects a reboot during APT. The runtime mask
		// remains until the planned reboot after all future configuration is ready.
		if !unitRunning(s.NM) {
			if err = m.target(s, "/etc/systemd/system/NetworkManager.service", fileImage{Kind: "link", Link: "/dev/null"}); err != nil {
				return err
			}
			if err = m.target(s, nmRuntimeMask, fileImage{Kind: "link", Link: "/dev/null"}); err != nil {
				return err
			}
			if _, err = m.Run(ctx, "systemctl", "daemon-reload"); err != nil {
				return err
			}
		}
		installer := m.Provision
		installer.Root = m.Root
		if err = installer.EnsureNetworkManager(ctx, p.Step); err != nil {
			return err
		}
		if err = m.verifySetupSources(s); err != nil {
			return err
		}
		// Never modify the old interfaces/networkd configuration; they are the
		// exact source used if the new stack fails its first-boot validation.
		if err = m.target(s, nmConfig, fileImage{Kind: "file", Data: []byte(nmConfiguration), Mode: 0644}); err != nil {
			return err
		}
		for _, profile := range s.Profiles {
			path := m.profilePath(s, profile)
			if err = m.target(s, path, fileImage{Kind: "file", Data: importKeyfile(profile), Mode: 0600}); err != nil {
				return err
			}
		}
		if err = p.Step("Désactivation et blocage des anciens gestionnaires pour les prochains démarrages"); err != nil {
			return err
		}
		for _, unit := range s.Units {
			if unit.Enabled == "enabled" || unit.Enabled == "enabled-runtime" {
				// systemctl disable can remove a local alias: snapshot it first,
				// and accept its temporary absence during crash recovery.
				path := "/etc/systemd/system/" + unit.Name
				found := false
				for _, f := range s.Files {
					found = found || f.Path == path
				}
				if !found {
					before, e := m.fileImage(path)
					if e != nil {
						return e
					}
					s.Files = append(s.Files, setupFile{Path: path, Before: before, After: fileImage{Kind: "link", Link: "/dev/null"}, Previous: []fileImage{{Kind: "absent"}}})
					if e = m.saveSetup(s); e != nil {
						return e
					}
				}

				if _, err = m.Run(ctx, "systemctl", "disable", unit.Name); err != nil {
					return err
				}
			}
			// Replacing a local unit is explicit and reversible: its file/symlink
			// is recorded before masking. No --now, stop, ifdown or flush here.
			if err = m.target(s, "/etc/systemd/system/"+unit.Name, fileImage{Kind: "link", Link: "/dev/null"}); err != nil {
				return err
			}
		}
		unitPath, err := m.nmUnitFile(s)
		if err != nil {
			return err
		}
		for _, path := range []string{"/etc/systemd/system/multi-user.target.wants/NetworkManager.service", "/etc/systemd/system/dbus-org.freedesktop.NetworkManager.service"} {
			if err = m.target(s, path, fileImage{Kind: "link", Link: unitPath}); err != nil {
				return err
			}
		}
		canonical, err := m.fileImage("/etc/systemd/system/NetworkManager.service")
		if err != nil {
			return err
		}
		if !unitRunning(s.NM) || canonical.Kind == "link" && canonical.Link == "/dev/null" {
			after := fileImage{Kind: "absent"}
			for _, f := range s.Files {
				if f.Path == "/etc/systemd/system/NetworkManager.service" && (f.Before.Kind == "file" || f.Before.Kind == "link" && f.Before.Link != "/dev/null") {
					after = f.Before
				}
			}
			if err = m.target(s, "/etc/systemd/system/NetworkManager.service", after); err != nil {
				return err
			}
		}
		if _, err = m.Run(ctx, "systemctl", "daemon-reload"); err != nil {
			return err
		}
		s.LastError = ""
		if s.Reboot {
			s.Phase = "awaiting-reboot"
			if err = m.saveSetup(s); err != nil {
				return err
			}
			return p.Step("NetworkManager installé et migration prête ; redémarrage nécessaire, réseau actuel maintenu jusqu’au redémarrage")
		}
		if err = m.target(s, nmRuntimeMask, fileImage{Kind: "absent"}); err != nil {
			return err
		}
		if _, err = m.Run(ctx, "systemctl", "daemon-reload"); err != nil {
			return err
		}
		s.Started = true
		if err = m.saveSetup(s); err != nil {
			return err
		}
		if _, err = m.Run(ctx, "systemctl", "start", nmUnit); err != nil {
			return err
		}
		for _, profile := range s.Profiles {
			if _, err = m.nm(ctx, "connection", "load", m.path(m.profilePath(s, profile))); err != nil {
				return err
			}
		}
		s.Phase = "verifying"
		s.Deadline = m.armDeadline(setupDeadlineKey(s.ID), m.setupMonotonic(), setupGrace)
		if err = m.saveSetup(s); err != nil {
			return err
		}
		if m.setupHealthy(ctx, s) {
			s.Phase = "complete"
			s.RetryAfter = time.Time{}
			if err = m.saveSetup(s); err != nil {
				return err
			}
			return p.Step("NetworkManager opérationnel ; autres gestionnaires bloqués, aucun redémarrage nécessaire")
		}
		return p.Step("NetworkManager démarré ; vérification de la connexion en cours, sans redémarrage")
	}
}
func (m *Manager) profilePath(s *setupState, p importedProfile) string {
	return "/etc/NetworkManager/system-connections/jeehost-import-" + s.ID + "-" + p.Name + ".nmconnection"
}
func (m *Manager) nmUnitFile(s *setupState) (string, error) {
	canonical := "/etc/systemd/system/NetworkManager.service"
	current, err := m.fileImage(canonical)
	if err != nil {
		return "", err
	}
	if current.Kind == "file" || current.Kind == "link" && current.Link != "/dev/null" {
		return canonical, nil
	}
	for _, f := range s.Files {
		if f.Path == canonical && (f.Before.Kind == "file" || f.Before.Kind == "link" && f.Before.Link != "/dev/null") {
			return canonical, nil
		}
	}
	for _, path := range []string{"/usr/lib/systemd/system/NetworkManager.service", "/lib/systemd/system/NetworkManager.service"} {
		if info, e := os.Stat(m.path(path)); e == nil && info.Mode().IsRegular() {
			return path, nil
		}
	}
	return "", errors.New("unité NetworkManager absente après installation ; anciens gestionnaires conservés pour reprise")
}

func (m *Manager) CancelNetworkManagerWork() tasks.Work {
	return func(ctx context.Context, p *tasks.Progress) error {
		s, err := m.loadSetup()
		if err != nil || s == nil {
			return err
		}
		if s.Phase == "complete" || s.Phase == "rolled-back" {
			return errors.New("aucune préparation réseau à annuler")
		}
		return m.rollbackSetup(ctx, s, p, "préparation de NetworkManager annulée")
	}
}
func (m *Manager) rollbackSetup(ctx context.Context, s *setupState, p *tasks.Progress, reason string) error {
	s.Phase = "rollback"
	s.LastError = reason
	s.RetryAfter = m.setupClock().Add(time.Minute)
	if err := m.saveSetup(s); err != nil {
		return err
	}
	if err := p.Step("Rétablissement des fichiers et des gestionnaires réseau précédents"); err != nil {
		return err
	}
	newBoot := s.BootID != m.read("/proc/sys/kernel/random/boot_id")
	if (newBoot || s.Started) && !unitRunning(s.NM) {
		units, err := m.networkUnits(ctx)
		if err != nil {
			return err
		}
		if unitRunning(units[nmUnit]) {
			if _, err := m.Run(ctx, "systemctl", "stop", nmUnit); err != nil {
				return err
			}
		}
	}
	var problems []error

	if unitRunning(s.NM) && len(s.Profiles) > 0 {
		uuids, err := m.nm(ctx, "--get-values", "UUID", "connection", "show")
		if err != nil {
			return err
		}
		for _, profile := range s.Profiles {
			// nmcli delete also removes the keyfile. Check ownership before
			// asking NM to delete, rather than only when restoring disk files.
			path := m.profilePath(s, profile)
			current, err := m.fileImage(path)
			if err != nil {
				return err
			}
			known := false
			for _, f := range s.Files {
				if f.Path != path {
					continue
				}
				known = sameImage(current, f.Before) || sameImage(current, f.After)
				for _, old := range f.Previous {
					known = known || sameImage(current, old)
				}
			}
			if !known {
				continue
			} // The restore loop reports the preserved edit.
			for _, id := range strings.Fields(uuids) {
				if id == profile.UUID {
					if _, err = m.nm(ctx, "connection", "delete", "uuid", id); err != nil {
						return err
					}
				}
			}
		}
	}
	for i := len(s.Files) - 1; i >= 0; i-- {
		f := s.Files[i]
		if newBoot && strings.HasPrefix(f.Path, "/run/") {
			continue
		}
		current, err := m.fileImage(f.Path)
		if err != nil {
			problems = append(problems, err)
			continue
		}
		if sameImage(current, f.Before) {
			continue
		}
		known := sameImage(current, f.After)
		for _, old := range f.Previous {
			known = known || sameImage(current, old)
		}
		if !known {
			problems = append(problems, fmt.Errorf("fichier réseau modifié par un tiers, conservé : %s", f.Path))
			continue
		}
		if err = m.writeImage(f.Path, f.Before); err != nil {
			problems = append(problems, err)
		}
	}
	// A newly installed package remains available, but cannot auto-start through
	// D-Bus after rollback while the previous stack owns the interfaces.
	if !s.InstalledBefore {
		path := "/etc/systemd/system/NetworkManager.service"
		current, err := m.fileImage(path)
		if err == nil && (current.Kind == "absent" || current.Kind == "link" && current.Link == "/dev/null") {
			err = m.writeImage(path, fileImage{Kind: "link", Link: "/dev/null"})
		} else if err == nil {
			err = errors.New("unité NetworkManager modifiée par un tiers, conservée")
		}
		if err != nil {
			problems = append(problems, err)
		}
	}
	if _, err := m.Run(ctx, "systemctl", "daemon-reload"); err != nil {
		problems = append(problems, err)
	}
	for _, u := range s.Units {
		if u.Enabled == "enabled" || u.Enabled == "enabled-runtime" {
			args := []string{"enable"}
			if u.Enabled == "enabled-runtime" {
				args = append(args, "--runtime")
			}
			if _, err := m.Run(ctx, "systemctl", append(args, u.Name)...); err != nil {
				problems = append(problems, err)
			}
		}
		if newBoot && unitRunning(u) && u.Load != "not-found" {
			if _, err := m.Run(ctx, "systemctl", "start", u.Name); err != nil {
				problems = append(problems, err)
			}
		}
	}
	if newBoot && (s.Resolver.Kind == "file" || s.Resolver.Kind == "link") {
		current, err := m.fileImage("/etc/resolv.conf")
		if err == nil && current.Kind == "file" && strings.Contains(string(current.Data), "Generated by NetworkManager") {
			if err = m.writeImage("/etc/resolv.conf", s.Resolver); err != nil {
				problems = append(problems, err)
			}
		}
	}
	if len(problems) > 0 {
		s.LastError = "Retour réseau incomplet ; reprise conservée : " + errors.Join(problems...).Error()
		_ = m.saveSetup(s)
		return errors.New(s.LastError)
	}
	s.Phase = "rolled-back"
	s.LastError = reason + " ; configuration précédente rétablie"
	if err := m.saveSetup(s); err != nil {
		return err
	}
	return p.Step(s.LastError)
}

package deploy

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/jeedom/jeehost/internal/atomicfile"
	"github.com/jeedom/jeehost/internal/docker"
	"github.com/jeedom/jeehost/internal/eeprom"
	"github.com/jeedom/jeehost/internal/network"
	"github.com/jeedom/jeehost/internal/provision"
	"github.com/jeedom/jeehost/internal/tasks"
)

type HostStatus struct {
	Status         string                    `json:"status"`
	Packages       []provision.PackageUpdate `json:"packages"`
	CheckedAt      time.Time                 `json:"checked_at"`
	RebootRequired bool                      `json:"reboot_required"`
	Error          string                    `json:"error,omitempty"`
}

func (m *Manager) hostStatusPath() string {
	return filepath.Join(filepath.Dir(m.StatePath), "host-check.json")
}
func (m *Manager) HostStatus() *HostStatus {
	var r HostStatus
	if atomicfile.ReadJSON(m.hostStatusPath(), &r) != nil {
		return nil
	}
	return &r
}

func (m *Manager) HostMaintainer() provision.Maintainer {
	if m.HostMaintenance.Run == nil {
		return provision.DefaultMaintainer()
	}
	return m.HostMaintenance
}

const HostUnattendedTask = "host-unattended-upgrades"

type HostUnattendedRequest struct {
	Frequency         *string `json:"frequency"`
	Enabled           *bool   `json:"enabled"`
	InstallDiagnostic bool    `json:"install_diagnostic"`
}

func (m *Manager) HostUnattendedWork(request HostUnattendedRequest, machine string, net *network.Manager) (tasks.Work, error) {
	if request.Frequency != nil {
		if request.Enabled != nil || request.InstallDiagnostic || !provision.ValidUnattendedFrequency(*request.Frequency) {
			return nil, errors.New("indiquez uniquement une fréquence valide pour les mises à jour automatiques")
		}
	} else if request.InstallDiagnostic == (request.Enabled != nil) {
		return nil, errors.New("choisissez une seule action pour les mises à jour automatiques")
	}
	enabled := request.Enabled != nil && *request.Enabled
	return func(ctx context.Context, p *tasks.Progress) error {
		if (enabled || request.InstallDiagnostic || request.Frequency != nil) && net != nil && net.SetupPending() {
			return errors.New("terminez la migration réseau avant d’activer les mises à jour automatiques")
		}
		if request.Frequency != nil {
			if err := p.Step("Configuration de la fréquence des mises à jour automatiques"); err != nil {
				return err
			}
			return m.HostMaintainer().SetUnattendedFrequency(ctx, *request.Frequency)
		}
		if request.InstallDiagnostic {
			return m.HostMaintainer().InstallRestartCheck(ctx, p.Step)
		}
		return m.HostMaintainer().SetUnattended(ctx, enabled, machine, p.Step)
	}, nil
}

func (m *Manager) HostWork(apply bool) tasks.Work {
	return func(ctx context.Context, p *tasks.Progress) (result error) {
		if m.Reason != "" {
			return errors.New(m.Reason)
		}
		if apply {
			var firmware eeprom.Status
			err := atomicfile.ReadJSON(filepath.Join(filepath.Dir(m.StatePath), "eeprom.json"), &firmware)
			if err != nil && !errors.Is(err, os.ErrNotExist) {
				return errors.New("état EEPROM illisible ; vérifiez-le avant une mise à jour système")
			}
			if firmware.Plan != nil || firmware.RebootRequired || firmware.ServiceGuard {
				return errors.New("préparation EEPROM en attente ; vérifiez-la et redémarrez avant la mise à jour système")
			}
		}
		ctx, cancel := context.WithTimeout(ctx, 45*time.Minute)
		defer cancel()
		host := m.HostMaintainer()
		r := HostStatus{Status: "unknown", Packages: []provision.PackageUpdate{}, CheckedAt: m.Now()}
		defer func() {
			if result != nil {
				r.Status = "unknown"
				r.Error = result.Error()
			}
			r.RebootRequired = host.RebootRequired()
			result = errors.Join(result, atomicfile.WriteJSON(m.hostStatusPath(), r))
		}()
		s, err := LoadState(m.StatePath)
		installed := !errors.Is(err, os.ErrNotExist)
		if err != nil && installed {
			return err
		}
		if installed && s.HostChange != nil && s.HostChange.Repair != nil {
			return errors.New("terminez le dépannage avant la maintenance hôte")
		}
		if installed && (s.Phase != "ready" || s.ImageChange != nil || s.Reset != nil || s.PendingStop) {
			return errors.New("terminez l'installation, l'arrêt ou le remplacement d'image avant la maintenance hôte")
		}
		packages, err := host.Check(ctx, p.Step)
		if err != nil {
			return err
		}
		r.Packages = packages
		r.Status = "current"
		if len(packages) > 0 {
			r.Status = "available"
		}
		if err = p.Step(fmt.Sprintf("%d paquet(s) à mettre à jour dans la distribution actuelle", len(packages))); err != nil {
			return err
		}
		for _, pkg := range packages {
			if err = p.Step(pkg.Name + " → " + pkg.Version); err != nil {
				return err
			}
		}
		if !apply {
			return nil
		}
		if installed && s.HostChange == nil {
			e, _, err := m.connectEngine(ctx)
			if err != nil {
				return err
			}
			defer e.Close()
			c, err := m.checkedJeedom(ctx, e, s)
			if err != nil {
				return err
			}
			s.HostChange = &HostChange{Mode: s.Mode, PreviousMode: s.PreviousMode, WasRunning: c.State.Running || (s.Mode == "auto" && s.Desired == "running")}
			s.Mode = "maintenance"
			if err = SaveState(m.StatePath, s); err != nil {
				return err
			}
			if err = m.syncPolicy(ctx, e, c, s); err != nil {
				return err
			}
		}
		if len(packages) > 0 {
			if err = host.Upgrade(ctx, p.Step); err != nil {
				return err
			}
		}
		if installed {
			e, _, err := m.connectEngine(ctx)
			if err != nil {
				return err
			}
			defer e.Close()
			c, err := m.checkedJeedom(ctx, e, s)
			if err != nil {
				return err
			}
			if err = m.restoreJeedomRuntime(ctx, e, c, s, true); err != nil {
				return err
			}
			s.Mode, s.PreviousMode = s.HostChange.Mode, s.HostChange.PreviousMode
			s.HostChange = nil
			if err = SaveState(m.StatePath, s); err != nil {
				return err
			}
			if err = m.syncPolicy(ctx, e, c, s); err != nil {
				return err
			}
		}
		r.Status = "updated"
		r.Packages = []provision.PackageUpdate{}
		return p.Step("Maintenance hôte terminée ; aucun redémarrage automatique de la machine. Les paquets retenus par APT restent inchangés.")
	}
}

// Restore the previous running state after host maintenance or a file repair.
// Rollback must also work if the original instance was already unhealthy.
func (m *Manager) restoreJeedomRuntime(ctx context.Context, e Engine, c docker.Container, s State, verify bool) error {
	if !s.HostChange.WasRunning {
		if c.State.Running {
			return e.Stop(ctx, c.ID)
		}
		return nil
	}
	if !c.State.Running {
		if err := m.CheckPort(); err != nil {
			return err
		}
		if err := e.Start(ctx, c.ID); err != nil {
			return err
		}
	}
	if verify {
		return m.waitHealthy(ctx, e, s)
	}
	return nil
}

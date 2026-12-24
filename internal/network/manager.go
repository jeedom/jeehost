package network

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/jeedom/jeehost/internal/atomicfile"
	"github.com/jeedom/jeehost/internal/netprobe"
	"github.com/jeedom/jeehost/internal/provision"
	"github.com/jeedom/jeehost/internal/tasks"
)

type Manager struct {
	IsLuna            func() bool
	wifiWarning       string
	Probe             func(context.Context, string, []string) bool
	Blocked           func() bool
	Diagnostic        func(string)
	uplinkMu          sync.Mutex
	uplinks           map[string]uplinkHealth
	priority          PriorityReport
	uplinkRevision    uint64
	cancelUplinkCheck context.CancelFunc

	ApplyDelay             time.Duration
	HotspotReadyTimeout    time.Duration
	ConnectionReadyTimeout time.Duration
	Tasks                  *tasks.Manager
	Root                   string
	Run                    Runner
	Timeout                time.Duration
	Provision              provision.Maintainer
	Addresses              func(string) ([]string, error)
	Now                    func() time.Time
	BeforeChange           func(context.Context) error
	CanResumeSetup         func() bool
	hotspotDiagnostics     map[string]string
	scans                  map[string][]AccessPoint
	mu                     sync.Mutex
	trafficMu              sync.Mutex
	traffic                map[string]trafficSample
	deadlineMu             sync.Mutex
	deadlines              map[string]time.Time
}

// Only messages built by the network controller may reach public task errors.
// Arbitrary command errors/outputs can include Wi-Fi secrets.
type applicationError struct{ message string }

func (e *applicationError) Error() string { return e.message }

func New(t *tasks.Manager) *Manager {
	return &Manager{Probe: netprobe.Probe, Tasks: t, Root: "/", Run: command, Timeout: ConfirmTimeout, ApplyDelay: 3 * time.Second, Provision: provision.DefaultMaintainer(), Addresses: osInterfaceAddresses, Now: time.Now}
}
func (m *Manager) pendingPath() string {
	return filepath.Join(filepath.Dir(m.Tasks.Dir), "network-pending.json")
}
func (m *Manager) load() (*Pending, error) {
	var p Pending
	err := atomicfile.ReadJSON(m.pendingPath(), &p)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, errors.New("état réseau invalide ; intervention locale nécessaire, configuration conservée")
	}
	if !uuidPattern.MatchString(p.ID) || !interfacePattern.MatchString(p.Interface) || p.Deadline.IsZero() || (p.Manager != "NetworkManager" && p.Manager != "systemd-networkd" && p.Manager != "ifupdown") || (p.Phase != "applying" && p.Phase != "waiting" && p.Phase != "confirmed" && p.Phase != "rollback") {
		return nil, errors.New("intention réseau invalide ; intervention locale nécessaire")
	}
	if len(p.WifiProfiles) > 128 {
		return nil, errors.New("trop de profils Wi-Fi enregistrés")
	}
	if p.HotspotRadio != nil {
		if p.Action != "hotspot" && p.Action != "hotspot-stop" {
			return nil, errors.New("restauration de radio Wi-Fi inattendue")
		}
		if err := p.HotspotRadio.validate(); err != nil {
			return nil, err
		}
		if after := p.HotspotRadio.After; after != nil && (p.Action != "hotspot" || after.ID != p.ID || after.Interface != p.Interface) {
			return nil, errors.New("radio hotspot incompatible avec l’opération enregistrée")
		}
	}
	if p.NoConfirmation && (p.Action != "hotspot" || len(p.WifiProfiles) != 0 || p.OldProfile != "") {
		return nil, errors.New("validation automatique réseau invalide ; configuration conservée")
	}
	for _, profile := range p.WifiProfiles {
		if profile.HotspotInterface != "" {
			if _, err := hotspotRules(profile.HotspotInterface, profile.HotspotNetwork, profile.UUID); err != nil {
				return nil, err
			}
		}
		if !uuidPattern.MatchString(profile.UUID) || profile.Device != "" && !interfacePattern.MatchString(profile.Device) {
			return nil, errors.New("sauvegarde Wi-Fi invalide")
		}
	}
	if dhcp := p.HotspotDHCP; dhcp != nil {
		if err := dhcp.validate(&p); err != nil {
			return nil, err
		}
	}
	if p.Candidate != "" && p.Candidate != "jeehost-"+p.ID {
		return nil, errors.New("profil réseau enregistré invalide")
	}
	if p.OldProfile != "" && !uuidPattern.MatchString(p.OldProfile) {
		return nil, errors.New("ancien profil réseau invalide")
	}
	if p.File != "" && !allowedFile(p.Manager, p.File) {
		return nil, errors.New("chemin réseau enregistré invalide")
	}
	if p.NewFile != "" && p.NewFile != "/etc/NetworkManager/system-connections/"+p.Candidate+".nmconnection" {
		return nil, errors.New("chemin Wi-Fi enregistré invalide")
	}
	return &p, nil
}
func allowedFile(manager, path string) bool {
	if filepath.Clean(path) != path {
		return false
	}
	if manager == "systemd-networkd" {
		return filepath.Dir(path) == "/etc/systemd/network" && filepath.Ext(path) == ".network"
	}
	return manager == "ifupdown" && (path == "/etc/network/interfaces" || filepath.Dir(path) == "/etc/network/interfaces.d")
}
func (m *Manager) save(p *Pending) error { return atomicfile.WriteJSON(m.pendingPath(), p) }
func (m *Manager) clear() error {
	if err := os.Remove(m.pendingPath()); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	d, err := os.Open(filepath.Dir(m.pendingPath()))
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}
func digest(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }

// Work runs under the common operation lock for application AND confirmation.
// Browser cancellation has no influence; service interruption leaves a durable undo.
func (m *Manager) Work(request Request) tasks.Work {
	return func(ctx context.Context, p *tasks.Progress) error {
		if err := request.Validate(); err != nil {
			return err
		}
		if m.BeforeChange != nil {
			if err := m.BeforeChange(ctx); err != nil {
				return err
			}
		}
		m.mu.Lock()
		current, err := m.load()
		if err == nil && current != nil {
			err = errors.New("un changement réseau attend déjà sa validation ou son retour arrière")
		}
		if err != nil {
			m.mu.Unlock()
			return err
		}
		m.mu.Unlock()
		pending, apply, err := m.prepare(ctx, request)
		m.mu.Lock()
		if err != nil {
			m.mu.Unlock()
			return err
		}
		message := "Ancienne configuration conservée ; confirmation requise après application"
		if pending.NoConfirmation {
			message = "Activation du hotspot ; restauration automatique en cas d'échec"
		}
		if err = p.Step(message); err != nil {
			m.mu.Unlock()
			return err
		}
		// The undo record must reach disk before any host mutation, including profile creation.
		if err = m.save(pending); err != nil {
			m.mu.Unlock()
			return err
		}
		m.mu.Unlock()
		select {
		case <-ctx.Done():
			return m.rollback(p)
		case <-time.After(m.ApplyDelay):
		}
		if err = apply(ctx); err == nil && (pending.Action == "" || pending.Action == "connect") {
			if err = p.Step("Connexion en cours ; attente de l’adresse IP…"); err == nil {
				var address string
				address, err = m.waitConnection(ctx, pending)
				if err == nil {
					pending.ExpectedIP = address
				}
			}
		}
		if err != nil {
			// Keep a useful, secret-free cause instead of losing an activation
			// failure behind the generic unconfirmed-change message.
			message := "application réseau en échec ; vérifiez les journaux NetworkManager"
			var public *applicationError
			if errors.As(err, &public) {
				message = public.message
			}
			return errors.Join(errors.New(message), m.rollback(p))
		}
		m.mu.Lock()
		pending.Phase = "waiting"
		applied := time.Now()
		pending.AppliedAt = applied.UTC()
		timeout := m.Timeout
		if timeout == 0 {
			timeout = ConfirmTimeout
		}
		// Échéance monotone en mémoire ; la valeur persistée sert à la reprise.
		pending.Deadline = m.armDeadline(pendingDeadlineKey(pending.ID), applied, timeout)
		if pending.NoConfirmation {
			pending.Phase = "confirmed"
		}
		err = m.save(pending)
		if err == nil && pending.NoConfirmation {
			err = m.clear()
		}
		m.mu.Unlock()
		if err != nil {
			return errors.Join(err, m.rollback(p))
		}
		if pending.NoConfirmation {
			return p.Step("Hotspot actif ; configuration conservée sans confirmation")
		}
		if err = p.Step("Réseau appliqué ; confirmez le nouvel accès avant expiration du délai"); err != nil {
			return errors.Join(err, m.rollback(p))
		}
		ticker := time.NewTicker(250 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				// Best effort rollback on graceful shutdown. A crash is handled by RecoverWork.
				return m.rollback(p)
			case <-ticker.C:
				m.mu.Lock()
				state, e := m.load()
				if e != nil {
					m.mu.Unlock()
					return e
				}
				if state == nil {
					m.mu.Unlock()
					return errors.New("intention réseau disparue pendant l'opération")
				}
				if state.Phase == "confirmed" {
					e = m.clear()
					m.mu.Unlock()
					if e != nil {
						return e
					}
					return p.Step("Nouvel accès confirmé ; configuration réseau conservée")
				}
				expired := m.deadlinePassed(pendingDeadlineKey(state.ID), time.Now(), state.Deadline) || state.Phase == "rollback"
				m.mu.Unlock()
				if expired {
					return m.rollback(p)
				}
			}
		}
	}
}
func (m *Manager) Confirm(id, localIP string, localCLI bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, err := m.load()
	if err != nil {
		return err
	}
	if p == nil || p.ID != id || p.Phase != "waiting" {
		return errors.New("aucun changement réseau en attente avec cet identifiant")
	}
	if m.deadlinePassed(pendingDeadlineKey(p.ID), time.Now(), p.Deadline) {
		return errors.New("délai expiré ; retour arrière en cours")
	}
	if !localCLI {
		local, err := netip.ParseAddr(localIP)
		if err != nil {
			return errors.New("adresse locale de la requête indisponible")
		}
		local = local.Unmap()
		if p.Action == "disconnect" || p.Action == "wifi-disable" || p.Action == "hotspot" || p.Action == "hotspot-stop" {
			if !local.IsGlobalUnicast() || local.IsLoopback() {
				return errors.New("confirmez depuis une connexion réseau active ou depuis la CLI locale")
			}
		} else if p.ExpectedIP != "" {
			if local.String() != p.ExpectedIP {
				return errors.New("confirmez depuis la nouvelle adresse IP affichée")
			}
		} else {
			// DHCP and Wi-Fi addresses are only known after activation. Confirm on an address
			// currently assigned to the selected interface, never via the old NIC or loopback.
			nic, e := m.Addresses(p.Interface)
			if e != nil {
				return e
			}
			found := false
			for _, a := range nic {
				prefix, e := netip.ParsePrefix(a)
				if e == nil && prefix.Addr().Unmap() == local {
					found = true
				}
			}
			if !found {
				return errors.New("confirmez depuis l'adresse de l'interface modifiée (ou depuis la CLI locale)")
			}
		}
	}
	p.Phase = "confirmed"
	return m.save(p)
}
func (m *Manager) Cancel(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, err := m.load()
	if err != nil {
		return err
	}
	if p == nil || p.ID != id || p.Phase != "waiting" {
		return errors.New("aucun changement à annuler")
	}
	p.Phase = "rollback"
	return m.save(p)
}
func (m *Manager) rollback(progress *tasks.Progress) error {
	m.mu.Lock()
	p, err := m.load()
	if err != nil {
		m.mu.Unlock()
		return err
	}
	if p == nil {
		m.mu.Unlock()
		return nil
	}
	if p.Phase == "confirmed" {
		err = m.clear()
		m.mu.Unlock()
		return err
	}
	p.Phase = "rollback"
	saveErr := m.save(p)
	m.mu.Unlock()
	logErr := progress.Step("Rétablissement de la configuration réseau précédente")
	// The original undo is already durable. A full disk must not prevent trying
	// to restore access just because a progress record cannot be written.

	ctx, cancel := context.WithTimeout(context.Background(), 55*time.Second)
	defer cancel()
	if err = m.undo(ctx, p); err != nil {
		return errors.Join(saveErr, logErr, fmt.Errorf("retour réseau incomplet ; état conservé pour reprise : %w", err))
	}
	m.mu.Lock()
	err = m.clear()
	m.mu.Unlock()
	if err != nil {
		return err
	}
	return errors.Join(saveErr, logErr, errors.New("changement non confirmé ou en échec ; configuration réseau précédente rétablie"))
}
func (m *Manager) Recover(ctx context.Context) error {
	m.mu.Lock()
	p, err := m.load()
	m.mu.Unlock()
	if err != nil {
		return err
	}
	if p == nil {
		return m.ReconcileSetup(ctx)
	}
	_, err = m.Tasks.Start(ctx, "network-recovery", func(_ context.Context, progress *tasks.Progress) error { return m.rollback(progress) })
	return err
}

func (m *Manager) PendingStatus() (*Change, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, err := m.load()
	if err != nil || p == nil {
		return nil, err
	}
	return p.Public(), nil
}

func (m *Manager) SaveScan(name string, aps []AccessPoint) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.scans == nil {
		m.scans = map[string][]AccessPoint{}
	}
	m.scans[name] = aps
}
func (m *Manager) Scans() map[string][]AccessPoint {
	m.mu.Lock()
	defer m.mu.Unlock()
	r := map[string][]AccessPoint{}
	for k, v := range m.scans {
		r[k] = append([]AccessPoint{}, v...)
	}
	return r
}

func (m *Manager) ScanWork(name string) tasks.Work {
	return func(ctx context.Context, p *tasks.Progress) error {
		aps, err := m.Scan(ctx, name)
		if err != nil {
			return err
		}
		m.SaveScan(name, aps)
		return p.Step("Recherche des réseaux Wi-Fi terminée")
	}
}

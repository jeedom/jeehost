package cellular

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jeedom/jeego/internal/atomicfile"
	"github.com/jeedom/jeego/internal/tasks"

	"github.com/jeedom/jeego/internal/nmutil"
)

func (m *Manager) InstallWork() tasks.Work {
	return func(ctx context.Context, p *tasks.Progress) error {
		if m.Blocked != nil && m.Blocked() {
			return errors.New("opération réseau ou mise à jour en cours")
		}
		err := m.Provision.EnsureCellular(ctx, p.Step)
		m.Refresh(ctx)
		return err
	}
}
func (m *Manager) legacy(ctx context.Context) bool {
	_, err := m.Run(ctx, "systemctl", "is-active", "--quiet", "jeedomLTE.service")
	return err == nil
}
func (m *Manager) ConfigureWork(r Request) tasks.Work {
	return func(ctx context.Context, p *tasks.Progress) error {
		if m.Blocked != nil && m.Blocked() {
			return errors.New("opération réseau ou mise à jour en cours")
		}
		if enabled, err := m.internetCheckEnabled(); err != nil {
			return err
		} else if !enabled {
			return errors.New("activez le contrôle Internet avant de configurer le secours 4G")
		}
		explicitPIN := r.PIN != ""
		if err := r.Validate(); err != nil {
			return err
		}
		if m.legacy(ctx) {
			return errors.New("le gestionnaire LTE historique est encore actif ; désactivez-le avant de confier le modem à Jeego")
		}
		if m.PrimaryInternet == nil {
			if _, err := m.primary(ctx, r.Primary); err != nil {
				return err
			}
		} else {
			r.Primary = ""
		}
		ds, err := m.modems(ctx)
		if err != nil {
			return err
		}
		d, err := findModem(ds, r.Modem, "")
		if err != nil {
			return err
		}
		if d.Unlock == "" || d.Unlock == "unknown" {
			return errors.New("état de la SIM indisponible ; attendez l’initialisation puis actualisez")
		}
		if d.Unlock != "none" && d.Unlock != "sim-pin" {
			return errors.New("SIM verrouillée : une intervention avec le code PUK ou auprès de l’opérateur est nécessaire")
		}
		s, err := m.load()
		if err != nil {
			return err
		}
		if s == nil {
			id, err := nmutil.NewUUID()
			if err != nil {
				return err
			}
			s = &state{UUID: id}
		}
		if s.Enabled && s.Device != "" && s.Device != d.Identifier {
			return errors.New("désactivez le secours avant de changer de modem")
		}
		if s.PINPending && !explicitPIN {
			return errors.New("saisissez explicitement le PIN pour autoriser une nouvelle tentative")
		}
		if r.PIN == "" {
			if (s.SIM == "" || d.SIM != s.SIM || s.Device != d.Identifier) && d.Unlock == "sim-pin" {
				return errors.New("SIM différente ; renseignez explicitement son PIN")
			}
			if s.SIM != "" && d.SIM == s.SIM && s.Device == d.Identifier {
				r.PIN = s.Request.PIN
			}
		}
		if r.Password == "" {
			r.Password = s.Request.Password
		}
		if d.Unlock == "sim-pin" && r.PIN == "" {
			return errors.New("la SIM demande son code PIN")
		}
		if err := p.Step("Configuration du modem ; connexion principale conservée"); err != nil {
			return err
		}
		s.Device = d.Identifier
		s.SIM = d.SIM
		s.Request = r
		s.Enabled = true
		s.Fallback = false
		s.PINPending = false
		s.NeedsApply = true
		if err := m.save(s); err != nil {
			return err
		}
		if err := m.activate(ctx, s, d, explicitPIN); err != nil {
			stopErr := m.stop(ctx, s)
			m.Refresh(ctx)
			return errors.Join(err, stopErr)
		}
		if err := m.resetInternetRecovery(s.UUID); err != nil {
			return err
		}
		m.mu.Lock()
		m.failures = 0
		m.healthySince = time.Time{}
		m.lastAttempt = time.Time{}
		m.internetUUID, m.internetFailures, m.internetHealthySince = s.UUID, 0, time.Time{}
		m.internetCheckedAt = time.Time{}
		m.mu.Unlock()
		m.note("standby", "")
		m.Refresh(ctx)
		return p.Step("Secours 4G activé ; surveillance Internet indépendante du navigateur")
	}
}
func hash(data []byte) string { h := sha256.Sum256(data); return hex.EncodeToString(h[:]) }
func profile(s *state) []byte {
	metric, dns := 60000, 30000
	if s.Fallback {
		metric, dns = 1, -2147483647
	}
	r := s.Request
	text := fmt.Sprintf("[connection]\nid=jeego-cellular-%s\nuuid=%s\ntype=gsm\nautoconnect=false\n\n[gsm]\ndevice-id=%s\napn=%s\n", s.UUID, s.UUID, nmutil.KeyfileEscape(s.Device), nmutil.KeyfileEscape(r.APN))
	if r.PIN != "" {
		text += "pin=" + r.PIN + "\npin-flags=0\n"
	}
	if r.Username != "" {
		text += "username=" + nmutil.KeyfileEscape(r.Username) + "\n"
	}
	if r.Password != "" {
		text += "password=" + nmutil.KeyfileEscape(r.Password) + "\npassword-flags=0\n"
	}
	for _, family := range []string{"ipv4", "ipv6"} {
		text += fmt.Sprintf("\n[%s]\nmethod=auto\nroute-metric=%d\ndns-priority=%d\n", family, metric, dns)
		if family == "ipv4" {
			text += "may-fail=false\n"
		} else {
			text += "may-fail=true\n"
		}
		if family == "ipv6" && !s.Fallback {
			text += "never-default=true\n"
		}
	}
	return []byte(text)
}
func (m *Manager) writeProfile(ctx context.Context, s *state) error {
	path := m.path("/etc/NetworkManager/system-connections/jeego-cellular-" + s.UUID + ".nmconnection")
	if info, err := os.Lstat(path); err == nil {
		if !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
			return errors.New("profil 4G non sûr ; fichier conservé")
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if (s.ProfileHash == "" || hash(b) != s.ProfileHash) && (s.PreviousHash == "" || hash(b) != s.PreviousHash) {
			return errors.New("profil 4G modifié hors de Jeego ; fichier conservé")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	data := profile(s)
	// Record both revisions before replacing the file, so a restart in either
	// half of the update can finish without overwriting a third-party change.
	if s.ProfileHash != hash(data) {
		s.PreviousHash = s.ProfileHash
		s.ProfileHash = hash(data)
	}
	if err := m.save(s); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	if err := atomicfile.Write(path, data, 0600); err != nil {
		return err
	}
	if _, err := m.nm(ctx, "connection", "load", path); err != nil {
		return err
	}
	s.PreviousHash = ""
	return m.save(s)
}
func (m *Manager) device(ctx context.Context, s *state) (string, error) {
	return m.activeDevice(ctx, s, true)
}

func (m *Manager) activeDevice(ctx context.Context, s *state, activatedOnly bool) (string, error) {
	raw, err := m.nm(ctx, "--fields", "UUID,DEVICE,STATE", "connection", "show", "--active")
	if err != nil {
		return "", err
	}
	for _, line := range strings.Split(raw, "\n") {
		fields := strings.Split(line, ":")
		if len(fields) == 3 && fields[0] == s.UUID && (!activatedOnly || fields[2] == "activated") {
			device := fields[1]
			if !nicPattern.MatchString(device) {
				return "", errors.New("interface 4G active invalide")
			}
			return device, nil
		}
	}
	return "", nil
}

// A modem's NM device may be cdc-wdm0/ttyUSB2, while its IP interface is
// wwan0/ppp0. Reapply targets the former; bound connectivity probes the latter.
func (m *Manager) ipDevice(ctx context.Context, device string) (string, error) {
	name, err := m.nm(ctx, "--get-values", "GENERAL.IP-IFACE", "device", "show", device)
	if err != nil || !nicPattern.MatchString(name) {
		return "", errors.New("interface IP du modem indisponible")
	}
	return name, nil
}
func (m *Manager) activate(ctx context.Context, s *state, d Modem, explicitPIN bool) error {
	if s.PINPending {
		return errors.New("tentative PIN suspendue ; vérifiez le PIN et enregistrez la configuration")
	}
	if d.Unlock != "none" {
		if d.Unlock != "sim-pin" {
			return errors.New("SIM verrouillée ; intervention opérateur nécessaire")
		}
		if (!explicitPIN && (d.SIM == "" || d.SIM != s.SIM)) || s.Request.PIN == "" {
			return errors.New("SIM non identifiée ou différente ; vérifiez le PIN puis enregistrez la configuration")
		}
		// Survives both command failure and process crash: never retry a PIN in a loop.
		s.PINPending = true
		if err := m.save(s); err != nil {
			return err
		}
	}
	if err := m.writeProfile(ctx, s); err != nil {
		return err
	}
	_, err := m.nm(ctx, "connection", "up", "uuid", s.UUID)
	if err != nil {
		return errors.New("connexion 4G en échec ; vérifiez SIM/PIN, APN, réception et forfait avant de réessayer")
	}
	// nmcli lists activating connections too: require the activated profile.
	device, err := m.device(ctx, s)
	if err != nil || device == "" {
		return errors.New("connexion 4G non prête ; vérifiez l’adresse IP du modem dans les journaux réseau")
	}
	s.PINPending = false
	if verified, err := m.modem(ctx, d.Path); err == nil && verified.SIM != "" {
		s.SIM = verified.SIM
	}
	s.NeedsApply = false
	return m.save(s)
}
func (m *Manager) priority(ctx context.Context, s *state) error {
	if err := m.writeProfile(ctx, s); err != nil {
		return err
	}
	device, err := m.device(ctx, s)
	if err != nil {
		return err
	}
	if device == "" {
		return errors.New("connexion 4G interrompue")
	}
	if _, err = m.nm(ctx, "device", "reapply", device); err == nil {
		s.NeedsApply = false
		return m.save(s)
	}
	// Older NetworkManager/driver combinations cannot reapply a GSM profile.
	_, err = m.nm(ctx, "connection", "up", "uuid", s.UUID)
	if err != nil {
		return err
	}
	s.NeedsApply = false
	return m.save(s)
}
func (m *Manager) DisableWork() tasks.Work {
	return func(ctx context.Context, p *tasks.Progress) error {
		s, err := m.load()
		if err != nil || s == nil {
			return err
		}
		if err := m.stop(ctx, s); err != nil {
			return err
		}
		m.note("disabled", "")
		m.Refresh(ctx)
		return p.Step("Secours 4G désactivé ; configuration et paquets conservés")
	}
}

func (m *Manager) stop(ctx context.Context, s *state) error {
	s.Enabled = false
	s.Fallback = false
	s.NeedsApply = true
	if err := m.save(s); err != nil {
		return err
	}
	device, err := m.device(ctx, s)
	if err != nil {
		return err
	}
	if device != "" {
		if _, err := m.nm(ctx, "connection", "down", "uuid", s.UUID); err != nil {
			return err
		}
	}
	if err := m.writeProfile(ctx, s); err != nil {
		return err
	}
	s.NeedsApply = false
	return m.save(s)
}

// PowerWork only touches the three documented Luna controls after positive
// hardware identification. It is explicit, never a generic USB/GPIO heuristic.
func (m *Manager) PowerWork() tasks.Work {
	return func(ctx context.Context, p *tasks.Progress) error {
		if m.IsLuna == nil || !m.IsLuna() {
			return errors.New("commande d’alimentation réservée à une Luna identifiée")
		}
		if m.legacy(ctx) {
			return errors.New("le gestionnaire LTE historique est encore actif")
		}
		// Revalidate a stale browser/CLI request before touching power/reset
		// controls. A detected modem is already powered, even without an APN or SIM.
		if modems, err := m.modems(ctx); err == nil && len(modems) > 0 {
			m.Refresh(ctx)
			return p.Step("Modem déjà détecté par ModemManager")
		}
		if err := p.Step("Allumage du modem Luna ; initialisation matérielle en cours"); err != nil {
			return err
		}
		for _, name := range []string{"ltepwr", "lteldo", "lterst"} {
			if err := os.WriteFile(m.path("/sys/class/leds/"+name+"/brightness"), []byte("1\n"), 0600); err != nil {
				return errors.New("commande d’alimentation du modem indisponible")
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(40 * time.Second):
		}
		m.Refresh(ctx)
		return p.Step("Modem alimenté ; détection terminée")
	}
}

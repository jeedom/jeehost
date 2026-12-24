// Package network configures one host interface with durable, unconfirmed rollback.
package network

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/jeedom/jeehost/internal/nmutil"
)

const (
	ConfirmTimeout = 120 * time.Second
	ApplyBodyLimit = 16 << 10 // Room for all client addresses on the hotspot's /24.
)

var interfacePattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,14}$`)
var uuidPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

type Request struct {
	Reservations *HotspotReservationUpdate `json:"reservations,omitempty"`
	Interface    string                    `json:"interface"`
	Mode         string                    `json:"mode,omitempty"`
	Address      string                    `json:"address,omitempty"`
	Mask         string                    `json:"mask,omitempty"`
	Gateway      string                    `json:"gateway,omitempty"`
	DNS          []string                  `json:"dns,omitempty"`
	Action       string                    `json:"action,omitempty"`
	SSID         string                    `json:"ssid,omitempty"`
	Password     string                    `json:"password,omitempty"`
	Security     string                    `json:"security,omitempty"`
}

func (r *Request) Validate() error {
	if !interfacePattern.MatchString(r.Interface) {
		return errors.New("interface invalide")
	}
	if update := r.Reservations; update != nil {
		if r.Action != "hotspot" || !uuidPattern.MatchString(update.Profile) || update.Entries == nil {
			return errors.New("les réservations DHCP exigent le profil du hotspot et une liste d’adresses")
		}
		for i := range update.Entries {
			update.Entries[i].MAC = clientMAC(strings.TrimSpace(update.Entries[i].MAC))
			update.Entries[i].IP = strings.TrimSpace(update.Entries[i].IP)
		}
		if err := validateHotspotReservations(update.Entries); err != nil {
			return err
		}
	}
	if r.Action != "" {
		if r.Mode != "" || r.Address != "" || r.Mask != "" || r.Gateway != "" || len(r.DNS) > 0 {
			return errors.New("séparez la configuration IP de la connexion Wi-Fi")
		}
		switch r.Action {
		case "connect", "hotspot":
			if len(r.SSID) == 0 || len(r.SSID) > 32 || strings.ContainsAny(r.SSID, "\x00\n\r") {
				return errors.New("SSID invalide (1 à 32 octets)")
			}
			if r.Action == "hotspot" && r.Security != "" && r.Security != "wpa-psk" && r.Security != "sae" {
				return errors.New("le hotspot exige WPA2 ou WPA3 personnel")
			}
			if r.Security == "" {
				r.Security = "wpa-psk"
			}
			if r.Security != "open" && r.Security != "wpa-psk" && r.Security != "sae" {
				return errors.New("sécurité Wi-Fi non prise en charge : ouvert, WPA personnel ou WPA3 personnel")
			}
			if r.Security == "open" && r.Password != "" {
				return errors.New("un réseau ouvert ne prend pas de mot de passe")
			}
			// Only an existing owned hotspot may reuse an empty key; prepareWifiMode
			// resolves and validates it under the operation lock before any mutation.
			if r.Security != "open" && !(r.Action == "hotspot" && r.Password == "") {
				_, hexErr := hex.DecodeString(r.Password)
				if (len(r.Password) < 8 || len(r.Password) > 63) && !(r.Security == "wpa-psk" && len(r.Password) == 64 && hexErr == nil) {
					return errors.New("clé Wi-Fi invalide (8 à 63 caractères, ou 64 chiffres hexadécimaux pour WPA)")
				}
				for _, c := range r.Password {
					if c < 32 || c == 127 {
						return errors.New("caractère de contrôle interdit dans la clé Wi-Fi")
					}
				}
			}
		case "disconnect", "wifi-disable", "hotspot-stop":
			if r.SSID != "" || r.Password != "" || r.Security != "" {
				return errors.New("déconnexion : aucun SSID ni secret attendu")
			}
		default:
			return errors.New("action Wi-Fi inconnue")
		}
		return nil
	}
	if r.SSID != "" || r.Password != "" || r.Security != "" {
		return errors.New("paramètres Wi-Fi inattendus")
	}
	if r.Mode == "dhcp" {
		if r.Address != "" || r.Mask != "" || r.Gateway != "" {
			return errors.New("DHCP : aucun paramètre fixe attendu")
		}
		return r.validateDNS(false)
	}
	if r.Mode != "static" {
		return errors.New("mode requis : dhcp ou static")
	}
	address := r.Address
	if r.Mask != "" {
		if strings.Contains(address, "/") {
			return errors.New("utilisez un CIDR ou un masque, pas les deux")
		}
		mask := net.ParseIP(r.Mask).To4()
		if mask == nil {
			return errors.New("masque IPv4 invalide")
		}
		ones, bits := net.IPMask(mask).Size()
		if bits != 32 {
			return errors.New("masque IPv4 non contigu")
		}
		address += fmt.Sprintf("/%d", ones)
	}
	p, err := netip.ParsePrefix(address)
	if err != nil || !p.Addr().Is4() || !usable(p.Addr()) || p.Bits() < 1 || p.Bits() > 30 {
		return errors.New("adresse fixe IPv4 et préfixe CIDR /1 à /30 requis")
	}
	b := p.Masked().Addr().As4()
	host := p.Addr().As4()
	broadcast := true
	for i := 0; i < 4; i++ {
		mask := net.CIDRMask(p.Bits(), 32)[i]
		if host[i] != b[i]|^mask {
			broadcast = false
		}
	}
	if p.Addr() == p.Masked().Addr() || broadcast {
		return errors.New("adresse réseau ou broadcast interdite")
	}
	g, err := netip.ParseAddr(r.Gateway)
	if err != nil || !g.Is4() || !usable(g) || !p.Contains(g) || g == p.Addr() || g == p.Masked().Addr() {
		return errors.New("passerelle IPv4 distincte dans le même sous-réseau requise")
	}
	gb := g.As4()
	gwBroadcast := true
	for i := 0; i < 4; i++ {
		if gb[i] != b[i]|^net.CIDRMask(p.Bits(), 32)[i] {
			gwBroadcast = false
		}
	}
	if gwBroadcast {
		return errors.New("passerelle broadcast interdite")
	}
	if err := r.validateDNS(true); err != nil {
		return err
	}
	r.Address = p.String()
	r.Mask = ""
	return nil
}

func (r *Request) validateDNS(required bool) error {
	if required && len(r.DNS) == 0 || len(r.DNS) > 4 {
		return errors.New("renseignez de 1 à 4 serveurs DNS")
	}
	for _, s := range r.DNS {
		ip, e := netip.ParseAddr(s)
		if e != nil || !ip.Is4() || !usable(ip) {
			return errors.New("adresse DNS IPv4 invalide ; les DNS IPv6 existants sont conservés")
		}
	}
	return nil
}
func usable(ip netip.Addr) bool {
	return ip.IsGlobalUnicast() && !ip.IsLoopback() && !ip.IsLinkLocalUnicast() && !ip.Is4In6()
}

type Interface struct {
	Radio     string   `json:"radio,omitempty"`
	Name      string   `json:"name"`
	Wireless  bool     `json:"wireless"`
	Hotspot   bool     `json:"hotspot,omitempty"`
	Mobile    bool     `json:"mobile,omitempty"`
	Up        bool     `json:"up"`
	Connected bool     `json:"connected"`
	SpeedMbps float64  `json:"speed_mbps,omitempty"`
	RxMbps    float64  `json:"rx_bitrate_mbps,omitempty"`
	Traffic   *Traffic `json:"traffic,omitempty"`
	SignalDBM *int     `json:"signal_dbm,omitempty"`
	Addresses []string `json:"addresses"`
	Manager   string   `json:"manager"`
	Mode      string   `json:"mode"`
	Gateway   string   `json:"gateway"`
	DNS       []string `json:"dns"`
	// Configured IPv4 servers are distinct from active DNS learned through DHCP/IPv6.
	DNSConfigured []string `json:"dns_configured"`
	SSID          string   `json:"ssid,omitempty"`
	Signal        *int     `json:"signal,omitempty"`
	Reason        string   `json:"reason,omitempty"`
	Profile       string   `json:"-"`
}
type AccessPoint struct {
	SSID     string `json:"ssid"`
	Signal   int    `json:"signal"`
	Security string `json:"security"`
	Active   bool   `json:"active"`
}
type WifiProfileUndo struct {
	UUID             string `json:"uuid"`
	Autoconnect      bool   `json:"autoconnect"`
	Device           string `json:"device,omitempty"`
	HotspotInterface string `json:"hotspot_interface,omitempty"`
	HotspotNetwork   string `json:"hotspot_network,omitempty"`
}
type Pending struct {
	HotspotDHCP    *hotspotDHCPChange  `json:"hotspot_dhcp,omitempty"`
	HotspotRadio   *hotspotRadioChange `json:"hotspot_radio,omitempty"`
	NoConfirmation bool                `json:"no_confirmation,omitempty"`
	WifiProfiles   []WifiProfileUndo   `json:"wifi_profiles,omitempty"`

	Action     string    `json:"action,omitempty"`
	After      []byte    `json:"after,omitempty"`
	ID         string    `json:"id"`
	Interface  string    `json:"interface"`
	Manager    string    `json:"manager"`
	Deadline   time.Time `json:"deadline"`
	AppliedAt  time.Time `json:"applied_at,omitzero"`
	ExpectedIP string    `json:"expected_ip,omitempty"`
	Phase      string    `json:"phase"`
	// Backup material is root-only and never serialized into API status.
	OldProfile string `json:"old_profile,omitempty"`
	Candidate  string `json:"candidate,omitempty"`
	File       string `json:"file,omitempty"`
	Before     []byte `json:"before,omitempty"`
	AfterHash  string `json:"after_hash,omitempty"`
	FileMode   uint32 `json:"file_mode,omitempty"`
	NewFile    string `json:"new_file,omitempty"`
}
type Change struct {
	NoConfirmation bool      `json:"no_confirmation,omitempty"`
	Action         string    `json:"action,omitempty"`
	ID             string    `json:"id"`
	Interface      string    `json:"interface"`
	Deadline       time.Time `json:"deadline"`
	AppliedAt      time.Time `json:"applied_at,omitzero"`
	ExpectedIP     string    `json:"expected_ip,omitempty"`
	Phase          string    `json:"phase"`
}

func (p Pending) Public() *Change {
	return &Change{NoConfirmation: p.NoConfirmation, Action: p.Action, ID: p.ID, Interface: p.Interface, Deadline: p.Deadline, AppliedAt: p.AppliedAt, ExpectedIP: p.ExpectedIP, Phase: p.Phase}
}

type Report struct {
	WifiWarning string `json:"wifi_warning,omitempty"`

	CheckedAt time.Time       `json:"checked_at"`
	Hotspot   *HotspotReport  `json:"hotspot,omitempty"`
	Priority  *PriorityReport `json:"priority,omitempty"`

	Setup      *SetupReport             `json:"setup,omitempty"`
	Interfaces []Interface              `json:"interfaces"`
	Scans      map[string][]AccessPoint `json:"scans,omitempty"`
	Pending    *Change                  `json:"pending,omitempty"`
	Error      string                   `json:"error,omitempty"`
}

type Runner func(context.Context, string, ...string) (string, error)

func command(ctx context.Context, name string, args ...string) (string, error) {
	timeout := 20 * time.Second
	if name == "nmcli" && len(args) >= 2 && args[0] == "--wait" && args[1] == "90" {
		timeout = 105 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = append(os.Environ(), "LC_ALL=C", "LANG=C", "SYSTEMD_COLORS=0")
	// Never include arguments or program output in errors (Wi-Fi credentials).
	out := nmutil.LimitedWriter{Limit: 1 << 20, Err: errNetworkOutputTooLarge}
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return "", fmt.Errorf("commande %s interrompue : %w", filepath.Base(name), ctx.Err())
		}
		return "", fmt.Errorf("commande %s en échec ; contrôlez le gestionnaire réseau de l'hôte", filepath.Base(name))
	}
	return strings.TrimRight(out.String(), "\r\n"), nil
}

var errNetworkOutputTooLarge = errors.New("réponse réseau trop volumineuse")

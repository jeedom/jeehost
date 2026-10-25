// Package cellular manages one optional mobile backup through ModemManager and
// NetworkManager. It never takes over Ethernet, Wi-Fi or foreign modem profiles.
package cellular

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/jeedom/jeego/internal/provision"
	"github.com/jeedom/jeego/internal/tasks"
)

var nicPattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,14}$`)
var uuidPattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
var pathPattern = regexp.MustCompile(`^/org/freedesktop/ModemManager1/Modem/[0-9]+$`)
var apnPattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9.-]{0,99}$`)
var pinPattern = regexp.MustCompile(`^[0-9]{4,8}$`)

type Request struct {
	Modem    string `json:"modem"`
	Primary  string `json:"primary,omitempty"`
	APN      string `json:"apn"`
	PIN      string `json:"pin,omitempty"`
	Username string `json:"username,omitempty"`
	Password string `json:"password,omitempty"`
}

func (r Request) Validate() error {
	if !pathPattern.MatchString(r.Modem) {
		return errors.New("sélectionnez un modem détecté")
	}
	if r.Primary != "" && (!nicPattern.MatchString(r.Primary) || r.Primary == "lo") {
		return errors.New("interface principale invalide")
	}
	if !apnPattern.MatchString(r.APN) {
		return errors.New("APN invalide")
	}
	if r.PIN != "" && !pinPattern.MatchString(r.PIN) {
		return errors.New("le PIN doit contenir 4 à 8 chiffres")
	}
	for _, s := range []string{r.Username, r.Password} {
		if len(s) > 128 || strings.ContainsAny(s, "\x00\n\r") {
			return errors.New("identifiants opérateur invalides")
		}
		for _, c := range s {
			if c < 32 || c == 127 {
				return errors.New("caractère de contrôle interdit")
			}
		}
	}
	return nil
}

type Modem struct {
	Path         string `json:"path"`
	Model        string `json:"model"`
	Manufacturer string `json:"manufacturer,omitempty"`
	Operator     string `json:"operator,omitempty"`
	State        string `json:"state"`
	Unlock       string `json:"unlock,omitempty"`
	Signal       *int   `json:"signal,omitempty"`
	Identifier   string `json:"-"`
	SIM          string `json:"-"`
}
type Settings struct {
	Modem       string `json:"modem,omitempty"`
	Enabled     bool   `json:"enabled"`
	Primary     string `json:"primary,omitempty"`
	APN         string `json:"apn"`
	Username    string `json:"username,omitempty"`
	HasPIN      bool   `json:"has_pin"`
	HasPassword bool   `json:"has_password"`
}
type Report struct {
	Installed bool      `json:"installed"`
	Available bool      `json:"available"`
	LunaPower bool      `json:"luna_power"`
	Modems    []Modem   `json:"modems"`
	Settings  *Settings `json:"settings,omitempty"`
	Phase     string    `json:"phase"`
	Reason    string    `json:"reason,omitempty"`
	CheckedAt time.Time `json:"checked_at,omitempty"`
}

// State and NetworkManager's keyfile are private. Never return this type from HTTP.
type state struct {
	UUID         string  `json:"uuid"`
	Device       string  `json:"device"`
	SIM          string  `json:"sim"`
	Request      Request `json:"request"`
	Enabled      bool    `json:"enabled"`
	Fallback     bool    `json:"fallback"`
	PINPending   bool    `json:"pin_pending"`
	ProfileHash  string  `json:"profile_hash,omitempty"`
	PreviousHash string  `json:"previous_hash,omitempty"`
	NeedsApply   bool    `json:"needs_apply,omitempty"`
}
type Runner func(context.Context, string, ...string) (string, error)
type Manager struct {
	PrimaryInternet func(context.Context) (bool, error)

	Tasks                *tasks.Manager
	Root                 string
	Run                  Runner
	Provision            provision.Maintainer
	Probe                func(context.Context, string, []string) bool
	Blocked              func() bool
	IsLuna               func() bool
	Now                  func() time.Time
	Diagnostic           func(phase, reason string)
	mu                   sync.Mutex
	report               Report
	failures             int
	healthySince         time.Time
	lastAttempt          time.Time
	internetUUID         string
	internetFailures     int
	internetHealthySince time.Time
	internetCheckedAt    time.Time
	lastNotePhase        string
	lastNoteReason       string
}

func New(t *tasks.Manager) *Manager {
	return &Manager{Tasks: t, Root: "/", Run: command, Provision: provision.DefaultMaintainer(), Probe: probe, Now: time.Now}
}
func (m *Manager) path(p string) string { return filepath.Join(m.Root, p) }
func (m *Manager) statePath() string {
	return filepath.Join(filepath.Dir(m.Tasks.Dir), "cellular.json")
}
func (m *Manager) nm(ctx context.Context, args ...string) (string, error) {
	return m.Run(ctx, "nmcli", append([]string{"--wait", "45", "--terse", "--escape", "no"}, args...)...)
}

type bounded struct{ b []byte }

func (b *bounded) Write(p []byte) (int, error) {
	if len(b.b)+len(p) > 1<<20 {
		return 0, errors.New("réponse 4G trop volumineuse")
	}
	b.b = append(b.b, p...)
	return len(p), nil
}
func command(ctx context.Context, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 50*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = append(os.Environ(), "LC_ALL=C", "LANG=C")
	var out bounded
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("commande %s en échec ; consultez les journaux système", name)
	}
	return strings.TrimSpace(string(out.b)), nil
}
func newUUID() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	b[6] = (b[6] & 15) | 64
	b[8] = (b[8] & 63) | 128
	h := hex.EncodeToString(b)
	return h[:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:], nil
}
func (m *Manager) Status() Report {
	m.mu.Lock()
	defer m.mu.Unlock()
	r := m.report
	r.Modems = append([]Modem{}, r.Modems...)
	if r.Settings != nil {
		s := *r.Settings
		r.Settings = &s
	}
	return r
}
func (m *Manager) note(phase, reason string) {
	m.mu.Lock()
	changed := phase != m.lastNotePhase || reason != m.lastNoteReason
	m.lastNotePhase, m.lastNoteReason = phase, reason
	m.report.Phase = phase
	m.report.Reason = reason
	diagnostic := m.Diagnostic
	m.mu.Unlock()
	if changed && diagnostic != nil && reason != "" && (phase == "error" || phase == "locked") {
		diagnostic(phase, reason)
	}
}

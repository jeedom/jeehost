package auth

import (
	"context"
	"crypto/subtle"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/jeedom/jeehost/internal/passwordgen"
)

var ErrRecovery = errors.New("Récupération absente, expirée ou non autorisée")
var ErrRecoveryBusy = errors.New("Une récupération est déjà en cours ; attendez son expiration")
var ErrRecoveryUnavailable = errors.New("Récupération par bouton indisponible sur cette box")
var ErrRecoveryCooldown = errors.New("Une récupération vient de se terminer sans appui ; réessayez dans quelques minutes")

const RecoveryLifetime = 2 * time.Minute
const RecoveryGrantLifetime = 30 * time.Second

// After a request ends without being used (expiry, cancellation, unconsumed
// grant), no other request can start for twice the time it stayed pending,
// whoever asks. Any LAN host may start a request, and the first short press
// approves it: this keeps a request pending at most a third of the time, so an
// unrelated press is unlikely to hand the new password to a waiting attacker.
// An immediate cancellation (dialog closed by mistake) costs only a few
// seconds; an expired request blocks a new one for four minutes.
const recoveryCooldownFactor = 2

type RecoveryStatus struct {
	CSRF     string    `json:"csrf_token,omitempty"`
	Expires  time.Time `json:"expires_at"`
	Approved bool      `json:"approved"`
}
type recoveryRequest struct {
	ID string
	RecoveryStatus
	Account string
	Started time.Time
}

// Recovery has no disk representation. Restarts discard all requests and grants.
// Physical events come from the onboard GPIO input or the legacy root-only socket.
type Recovery struct {
	Sessions  *Manager
	Available func() bool
	// OnWaiting receives the physical confirmation deadline, or zero when the wait ends.
	OnWaiting func(time.Time)
	// Logger records requests and approvals, never tokens or passwords.
	Logger    *slog.Logger
	now       func() time.Time
	mu        sync.Mutex
	request   *recoveryRequest
	attempts  map[string]attempt
	pressed   bool
	pressTime time.Time
	busy      bool
	nextStart time.Time
}

func NewRecovery(sessions *Manager, available func() bool) *Recovery {
	return &Recovery{Sessions: sessions, Available: available, now: time.Now, attempts: make(map[string]attempt)}
}
func (r *Recovery) Enabled() bool { return r != nil && r.Available != nil && r.Available() }
func (r *Recovery) account() string {
	if r.Sessions.account != nil {
		return r.Sessions.account()
	}
	return ""
}
func (r *Recovery) prune(now time.Time) {
	if r.request != nil && (!r.request.Expires.After(now) || r.request.Account != r.account()) {
		r.log("Demande de récupération physique expirée sans être utilisée")
		r.end(now)
	}
}

// end requires r.mu. It discards an unused request and delays the next one.
func (r *Recovery) end(now time.Time) {
	pending := min(max(now.Sub(r.request.Started), 0), RecoveryLifetime+RecoveryGrantLifetime)
	r.nextStart = now.Add(recoveryCooldownFactor * pending)
	if !r.request.Approved && r.OnWaiting != nil {
		r.OnWaiting(time.Time{})
	}
	r.request = nil
}
func (r *Recovery) log(message string, args ...any) {
	if r.Logger != nil {
		r.Logger.Warn(message, append([]any{"subsystem", "auth"}, args...)...)
	}
}
func (r *Recovery) Start(peer string) (string, RecoveryStatus, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.Enabled() {
		return "", RecoveryStatus{}, ErrRecoveryUnavailable
	}
	now := r.now()
	r.prune(now)
	if r.request != nil || r.busy || r.pressed {
		return "", RecoveryStatus{}, ErrRecoveryBusy
	}
	if now.Before(r.nextStart) {
		return "", RecoveryStatus{}, ErrRecoveryCooldown
	}
	if !permitAttempt(r.attempts, peer, now, 3, time.Minute) {
		return "", RecoveryStatus{}, ErrLimited
	}
	token, err := Random()
	if err != nil {
		return "", RecoveryStatus{}, ErrUnavailable
	}
	csrf, err := Random()
	if err != nil {
		return "", RecoveryStatus{}, ErrUnavailable
	}
	s := RecoveryStatus{CSRF: csrf, Expires: now.Add(RecoveryLifetime)}
	// A press already in progress was refused above: an appui started before
	// this request can never approve it.
	r.request = &recoveryRequest{ID: digest(token), RecoveryStatus: s, Account: r.account(), Started: now}
	if r.OnWaiting != nil {
		r.OnWaiting(s.Expires)
	}
	r.log("Demande de récupération physique créée ; en attente d’un appui court", "peer", peer)
	return token, s, nil
}
func (r *Recovery) lookup(token string) bool {
	if len(token) != 64 || r.request == nil || subtle.ConstantTimeCompare([]byte(digest(token)), []byte(r.request.ID)) != 1 {
		return false
	}
	r.prune(r.now())
	return r.request != nil
}
func (r *Recovery) Status(token string) (RecoveryStatus, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.lookup(token) {
		return RecoveryStatus{}, ErrRecovery
	}
	if !r.Enabled() {
		return RecoveryStatus{}, ErrRecoveryUnavailable
	}
	return r.request.RecoveryStatus, nil
}
func (r *Recovery) Cancel(token, csrf string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.lookup(token) || !sameRecoveryCSRF(csrf, r.request.CSRF) {
		return ErrRecovery
	}
	r.end(r.now())
	return nil
}
func sameRecoveryCSRF(a, b string) bool {
	return len(a) == 64 && subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

// Button returns whether the normal button handler must skip this event. A
// captured release is consumed even if the web request expired in the meantime.
// Only a press followed by a release <1s grants recovery. Long presses never do.
func (r *Recovery) Button(action string, seen int) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := r.now()
	r.prune(now)
	if action == "released" && r.pressed {
		r.pressed = false
		elapsed := now.Sub(r.pressTime)
		if r.request != nil && !r.request.Approved && seen == 0 && elapsed >= 0 && elapsed < time.Second && r.Enabled() {
			r.approve(now)
		}
		return true
	}
	if r.request == nil || !r.Enabled() {
		return false
	}
	if action == "pressed" {
		if !r.pressed {
			r.pressTime = now
		}
		r.pressed = true
		return true
	}
	return false
}

// PhysicalPress receives a complete gesture from the native GPIO device. Use
// kernel event times so buffered input cannot approve a later browser request.
func (r *Recovery) PhysicalPress(pressed, released time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := r.now()
	r.prune(now)
	if r.request == nil || r.request.Approved || !r.Enabled() || pressed.Before(r.request.Started) ||
		!released.After(pressed) || released.Sub(pressed) >= time.Second || released.After(now) ||
		!now.Before(released.Add(RecoveryGrantLifetime)) {
		return
	}
	r.approve(released)
}

func (r *Recovery) approve(when time.Time) {
	if r.OnWaiting != nil {
		r.OnWaiting(time.Time{})
	}
	r.request.Approved = true
	r.request.Expires = when.Add(RecoveryGrantLifetime)
	r.log("Demande de récupération physique approuvée par un appui court")
}

// Finish consumes the physical grant before changing root. The new password is
// returned only by this call, never by Status, a task, or a subsequent retry.
func (r *Recovery) Finish(ctx context.Context, token, csrf string) (string, error) {
	r.mu.Lock()
	if !r.lookup(token) || !r.request.Approved || !sameRecoveryCSRF(csrf, r.request.CSRF) {
		r.mu.Unlock()
		return "", ErrRecovery
	}
	if !r.Enabled() {
		r.mu.Unlock()
		return "", ErrRecoveryUnavailable
	}
	account := r.request.Account
	r.request = nil
	r.busy = true
	r.mu.Unlock()
	defer func() { r.mu.Lock(); r.busy = false; r.mu.Unlock() }()
	next, err := randomPassword()
	if err != nil {
		return "", err
	}
	if err := r.Sessions.resetPassword(ctx, next, account); err != nil {
		return "", err
	}
	r.log("Mot de passe root remplacé par récupération physique ; sessions révoquées")
	return next, nil
}

func randomPassword() (string, error) {
	password, err := passwordgen.Generate()
	if err != nil {
		return "", ErrUnavailable
	}
	return password, nil
}

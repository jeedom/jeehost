package auth

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"sync"
	"time"
)

var ErrRecovery = errors.New("Récupération absente, expirée ou non autorisée")
var ErrRecoveryBusy = errors.New("Une récupération est déjà en cours ; attendez son expiration")
var ErrRecoveryUnavailable = errors.New("Récupération par bouton indisponible sur cette box")

const RecoveryLifetime = 2 * time.Minute
const RecoveryGrantLifetime = 30 * time.Second

type RecoveryStatus struct {
	CSRF     string    `json:"csrf_token,omitempty"`
	Expires  time.Time `json:"expires_at"`
	Approved bool      `json:"approved"`
}
type recoveryRequest struct {
	ID string
	RecoveryStatus
	Account string
}

// Recovery has no disk representation. Restarts discard all requests and grants.
// The physical hook supplies events through the root-only Unix socket, never
// through a public endpoint or the machine API.
type Recovery struct {
	Sessions  *Manager
	Available func() bool
	now       func() time.Time
	mu        sync.Mutex
	request   *recoveryRequest
	attempts  map[string]attempt
	pressed   bool
	pressTime time.Time
	busy      bool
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
		r.request = nil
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
	if !permitAttempt(r.attempts, peer, now, 3) {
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
	r.request = &recoveryRequest{ID: digest(token), RecoveryStatus: s, Account: r.account()}
	// An appui started before this request can never approve it.
	r.pressed = false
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
	r.request = nil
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
			r.request.Approved = true
			r.request.Expires = now.Add(RecoveryGrantLifetime)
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
	return next, nil
}

func randomPassword() (string, error) {
	data := make([]byte, 24)
	defer clear(data)
	if _, err := rand.Read(data); err != nil {
		return "", ErrUnavailable
	}
	return base64.RawURLEncoding.EncodeToString(data), nil
}

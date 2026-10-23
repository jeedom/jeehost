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

const RecoveryLifetime = 2 * time.Minute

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
func (r *Recovery) prune() {
	if r.request != nil && (!r.request.Expires.After(r.now()) || r.request.Account != r.account()) {
		r.request = nil
	}
}
func (r *Recovery) Start(peer string) (string, RecoveryStatus, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.Enabled() {
		return "", RecoveryStatus{}, ErrUnavailable
	}
	r.prune()
	if r.request != nil || r.busy || r.pressed {
		return "", RecoveryStatus{}, ErrRecoveryBusy
	}
	for key, a := range r.attempts {
		if !a.Until.After(r.now()) {
			delete(r.attempts, key)
		}
	}
	a := r.attempts[peer]
	if a.Count >= 3 || len(r.attempts) >= 1024 {
		return "", RecoveryStatus{}, ErrLimited
	}
	if a.Count == 0 {
		a.Until = r.now().Add(time.Minute)
	}
	a.Count++
	r.attempts[peer] = a
	token, err := Random()
	if err != nil {
		return "", RecoveryStatus{}, ErrUnavailable
	}
	csrf, err := Random()
	if err != nil {
		return "", RecoveryStatus{}, ErrUnavailable
	}
	s := RecoveryStatus{CSRF: csrf, Expires: r.now().Add(RecoveryLifetime)}
	r.request = &recoveryRequest{ID: digest(token), RecoveryStatus: s, Account: r.account()}
	// An appui started before this request can never approve it.
	r.pressed = false
	return token, s, nil
}
func (r *Recovery) lookup(token string) bool {
	r.prune()
	return len(token) == 64 && r.request != nil && subtle.ConstantTimeCompare([]byte(digest(token)), []byte(r.request.ID)) == 1
}
func (r *Recovery) Status(token string) (RecoveryStatus, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.Enabled() || !r.lookup(token) {
		return RecoveryStatus{}, ErrRecovery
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
	r.prune()
	if action == "released" && r.pressed {
		r.pressed = false
		if r.Enabled() && r.request != nil && !r.request.Approved && seen == 0 && r.now().Sub(r.pressTime) >= 0 && r.now().Sub(r.pressTime) < time.Second {
			r.request.Approved = true
			r.request.Expires = r.now().Add(30 * time.Second)
		}
		return true
	}
	if !r.Enabled() || r.request == nil {
		return false
	}
	if action == "pressed" {
		if !r.pressed {
			r.pressTime = r.now()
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
	if !r.Enabled() || !r.lookup(token) || !r.request.Approved || !sameRecoveryCSRF(csrf, r.request.CSRF) {
		r.mu.Unlock()
		return "", ErrRecovery
	}
	account := r.request.Account
	r.request = nil
	r.busy = true
	r.mu.Unlock()
	defer func() { r.mu.Lock(); r.busy = false; r.mu.Unlock() }()
	data := make([]byte, 24)
	if _, err := rand.Read(data); err != nil {
		return "", ErrUnavailable
	}
	next := base64.RawURLEncoding.EncodeToString(data)
	clear(data)
	if err := r.Sessions.resetPassword(ctx, next, account); err != nil {
		return "", err
	}
	return next, nil
}

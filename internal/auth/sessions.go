// Package auth owns web sessions. Passwords are used only by the PAM worker.
package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/jeedom/jeehost/internal/atomicfile"
)

const Lifetime = 24 * time.Hour
const LoginAttemptWindow = 5 * time.Minute

// maxSessions bounds the persisted file; the oldest session is revoked beyond it.
const maxSessions = 64

// The classification of factory credentials changed; old sessions must log in
// again because they may have been unrestricted while using a default password.
const sessionSchema = 3

var ErrCredentials = errors.New("Identifiants incorrects ou compte root indisponible")
var ErrLimited = errors.New("Trop de tentatives ; réessayez après le délai de blocage")
var ErrUnavailable = errors.New("Authentification système indisponible")

type Backend interface {
	Authenticate(context.Context, string) error
	ChangePassword(context.Context, string, string) error
}
type Session struct {
	MustChangePassword bool      `json:"must_change_password,omitempty"`
	ID                 string    `json:"id"`
	CSRF               string    `json:"csrf"`
	Expires            time.Time `json:"expires_at"`
	ctx                context.Context
	cancel             context.CancelFunc
}

func (s Session) Context() context.Context { return s.ctx }

type saved struct {
	Schema   int       `json:"schema_version"`
	Identity string    `json:"identity"`
	Account  string    `json:"account"`
	Sessions []Session `json:"sessions"`
}
type attempt struct {
	Count int
	Until time.Time
}
type Manager struct {
	backend     Backend
	path        string
	identity    string
	account     func() string
	stamp       string
	now         func() time.Time
	mu          sync.Mutex
	credentials sync.RWMutex
	sessions    map[string]Session
	attempts    map[string]attempt
	workers     chan struct{}
}

func New(backend Backend, path, identity string, account func() string) (*Manager, error) {
	m := &Manager{backend: backend, path: path, identity: identity, account: account, now: time.Now, sessions: make(map[string]Session), attempts: make(map[string]attempt), workers: make(chan struct{}, 4)}
	if backend == nil {
		return nil, ErrUnavailable
	}
	if account != nil {
		m.stamp = account()
	}
	if path != "" {
		var data saved
		if err := atomicfile.ReadJSON(path, &data); err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		} else if err == nil && data.Schema == sessionSchema && data.Identity == identity && data.Account == m.stamp {
			if len(data.Sessions) > maxSessions {
				return nil, ErrUnavailable
			}
			for _, s := range data.Sessions {
				if len(s.ID) != 64 || len(s.CSRF) != 64 || !s.Expires.After(m.now()) || s.Expires.After(m.now().Add(Lifetime)) {
					continue
				}
				s.ctx, s.cancel = context.WithDeadline(context.Background(), s.Expires)
				m.sessions[s.ID] = s
			}
		}
	}
	return m, nil
}
func Random() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}
func digest(token string) string { v := sha256.Sum256([]byte(token)); return hex.EncodeToString(v[:]) }
func validSecret(value string) bool {
	return len(value) > 0 && len(value) <= 1024 && !strings.ContainsRune(value, 0)
}
func (m *Manager) save() error {
	if m.path == "" {
		return nil
	}
	data := saved{Schema: sessionSchema, Identity: m.identity, Account: m.stamp}
	for _, s := range m.sessions {
		data.Sessions = append(data.Sessions, s)
	}
	return atomicfile.WriteJSON(m.path, data)
}

// revokeAll requires m.mu. Sessions and their console contexts share this
// invalidation path for account changes, password updates and shutdown.
func (m *Manager) revokeAll() {
	for _, s := range m.sessions {
		s.cancel()
	}
	clear(m.sessions)
}
func (m *Manager) prune() {
	if m.account != nil {
		if stamp := m.account(); stamp != m.stamp {
			m.revokeAll()
			m.stamp = stamp
		}
	}
	now := m.now()
	for id, s := range m.sessions {
		if !s.Expires.After(now) {
			s.cancel()
			delete(m.sessions, id)
		}
	}
}
func (m *Manager) Lookup(token string) (Session, bool) {
	if len(token) != 64 {
		return Session{}, false
	}
	return m.lookupID(digest(token))
}
func (m *Manager) lookupID(id string) (Session, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.sessions[id]; !ok {
		return Session{}, false
	}
	m.prune()
	s, ok := m.sessions[id]
	return s, ok
}

// permitAttempt is shared by login and physical recovery. The caller owns the
// map's lock; each path keeps its own quota and bounded table.
func permitAttempt(attempts map[string]attempt, peer string, now time.Time, limit int, window time.Duration) bool {
	for key, a := range attempts {
		if !a.Until.After(now) {
			delete(attempts, key)
		}
	}
	a := attempts[peer]
	if a.Count >= limit || len(attempts) >= 1024 {
		return false
	}
	if a.Count == 0 {
		a.Until = now.Add(window)
	}
	a.Count++
	attempts[peer] = a
	return true
}
func (m *Manager) permit(peer string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return permitAttempt(m.attempts, peer, m.now(), 5, LoginAttemptWindow)
}

// clearAttempts forgets a peer's failures after a successful PAM check, so
// legitimate re-authentications never accumulate into a lockout.
func (m *Manager) clearAttempts(peer string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.attempts, peer)
}

// acquireWorker counts an attempt only once a PAM worker is available: a
// saturated server must not consume the peer's quota.
func (m *Manager) acquireWorker(peer string) (func(), error) {
	select {
	case m.workers <- struct{}{}:
	default:
		return nil, ErrLimited
	}
	if !m.permit(peer) {
		<-m.workers
		return nil, ErrLimited
	}
	return func() { <-m.workers }, nil
}

// evictOldest requires m.mu. It revokes the session closest to expiry (the
// oldest one) exactly like Logout, including its console context, so a new
// device is never refused for 24 h because of forgotten sessions.
func (m *Manager) evictOldest() {
	oldest := ""
	for id, s := range m.sessions {
		if oldest == "" || s.Expires.Before(m.sessions[oldest].Expires) {
			oldest = id
		}
	}
	if s, ok := m.sessions[oldest]; ok {
		s.cancel()
		delete(m.sessions, oldest)
	}
}
func (m *Manager) passwordChanged() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.revokeAll()
	if m.account != nil {
		m.stamp = m.account()
	}
	return m.save()
}
func (m *Manager) Login(ctx context.Context, password, peer string) (string, Session, error) {
	if !validSecret(password) {
		return "", Session{}, ErrCredentials
	}
	release, err := m.acquireWorker(peer)
	if err != nil {
		return "", Session{}, err
	}
	defer release()
	m.credentials.RLock()
	defer m.credentials.RUnlock()
	if err := m.backend.Authenticate(ctx, password); err != nil {
		return "", Session{}, err
	}
	token, err := Random()
	if err != nil {
		return "", Session{}, ErrUnavailable
	}
	csrf, err := Random()
	if err != nil {
		return "", Session{}, ErrUnavailable
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.prune()
	for len(m.sessions) >= maxSessions {
		m.evictOldest()
	}
	s := Session{ID: digest(token), CSRF: csrf, Expires: m.now().Add(Lifetime), MustChangePassword: IsFactoryPassword(password)}
	s.ctx, s.cancel = context.WithDeadline(context.Background(), s.Expires)
	m.sessions[s.ID] = s
	if err = m.save(); err != nil {
		s.cancel()
		delete(m.sessions, s.ID)
		return "", Session{}, ErrUnavailable
	}
	delete(m.attempts, peer)
	return token, s, nil
}
func (m *Manager) Logout(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if s, ok := m.sessions[id]; ok {
		s.cancel()
		delete(m.sessions, id)
	}
	return m.save()
}
func (m *Manager) ChangePassword(ctx context.Context, session Session, current, next, peer string) error {
	if IsFactoryPassword(next) {
		return errors.New("Le mot de passe usine ne peut pas être réutilisé")
	}
	if !validSecret(current) || !validSecret(next) || len(next) < 8 || current == next {
		return errors.New("Saisissez le mot de passe actuel et un nouveau mot de passe différent d’au moins 8 caractères")
	}
	release, err := m.acquireWorker(peer)
	if err != nil {
		return err
	}
	defer release()
	m.credentials.Lock()
	defer m.credentials.Unlock()
	// Recheck after waiting for another password operation.
	_, ok := m.lookupID(session.ID)
	if !ok {
		return ErrCredentials
	}
	if err := m.backend.ChangePassword(ctx, current, next); err != nil {
		return err
	}
	m.clearAttempts(peer)
	return m.passwordChanged()
}

const factoryPassword = "Mjeedom96"

func factoryPasswords() [2]string { return [2]string{factoryPassword, "jeedom"} }

// IsFactoryPassword checks known public image credentials, never a shadow hash
// (whose salt differs between images). The submitted secret is not persisted.
func IsFactoryPassword(password string) bool {
	for _, candidate := range factoryPasswords() {
		if password == candidate {
			return true
		}
	}
	return false
}

// RetireFactoryPassword is a startup-only operation, before accepting clients.
// Never replace a password unless physical recovery is installed and usable.
// The random replacement is discarded, not returned or persisted.
func (m *Manager) RetireFactoryPassword(ctx context.Context, recoverable func() bool) (bool, error) {
	if recoverable == nil || !recoverable() {
		return false, nil
	}
	m.credentials.Lock()
	defer m.credentials.Unlock()
	for _, current := range factoryPasswords() {
		if err := m.backend.Authenticate(ctx, current); err != nil {
			if errors.Is(err, ErrCredentials) {
				continue // Preserve personal passwords and disabled accounts.
			}
			return false, err
		}
		next, err := randomPassword()
		if err != nil {
			return false, err
		}
		if !recoverable() {
			return false, ErrRecoveryUnavailable
		}
		// PAM reauthenticates the matching credential; no privileged reset.
		if err := m.backend.ChangePassword(ctx, current, next); err != nil {
			return false, err
		}
		return true, m.passwordChanged()
	}
	return false, nil
}

// Authorize requires a fresh PAM check for changes to persistent SSH access.
// The credential lock also serializes the mutation with password changes.
func (m *Manager) Authorize(ctx context.Context, session Session, password, peer string, work func() error) error {
	if !validSecret(password) {
		return ErrCredentials
	}
	release, err := m.acquireWorker(peer)
	if err != nil {
		return err
	}
	defer release()
	m.credentials.RLock()
	defer m.credentials.RUnlock()
	s, ok := m.lookupID(session.ID)
	if !ok || s.MustChangePassword {
		return ErrCredentials
	}
	if err := m.backend.Authenticate(ctx, password); err != nil {
		return err
	}
	m.clearAttempts(peer)
	return work()
}

// resetPassword is reachable only after a one-use physical recovery grant.
// Ordinary login and password-change endpoints cannot call it.
func (m *Manager) resetPassword(ctx context.Context, next, expectedAccount string) error {
	backend, ok := m.backend.(interface {
		ResetPassword(context.Context, string) error
	})
	if !ok || !validSecret(next) || len(next) < 8 || IsFactoryPassword(next) {
		return ErrUnavailable
	}
	m.credentials.Lock()
	defer m.credentials.Unlock()
	if expectedAccount != "" && m.account != nil && m.account() != expectedAccount {
		return ErrRecovery
	}
	if err := backend.ResetPassword(ctx, next); err != nil {
		return err
	}
	return m.passwordChanged()
}
func (m *Manager) Close() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.revokeAll()
}

package deploy

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jeedom/jeego/internal/docker"
	"github.com/jeedom/jeego/internal/lock"
	"github.com/jeedom/jeego/internal/tasks"
)

type Accounts struct {
	InstanceID string   `json:"instance_id"`
	Users      []string `json:"users"`
}

type PasswordRequest struct {
	InstanceID string `json:"instance_id"`
	Login      string `json:"login"`
	Confirm    bool   `json:"confirm"`
}

func validLogin(login string) bool {
	return login != "" && len(login) <= 255 && utf8.ValidString(login) && !strings.ContainsFunc(login, unicode.IsControl)
}

func (r PasswordRequest) Validate() error {
	if !r.Confirm || !validLogin(r.Login) || len(r.InstanceID) != 32 {
		return errors.New("compte, installation et confirmation de réinitialisation requis")
	}
	return nil
}

type accountExecutor interface {
	Exec(context.Context, string, []string) ([]byte, error)
}

// accountContainer is only called with the common operation lock held.
func (m *Manager) accountContainer(ctx context.Context, instanceID string) (Engine, docker.Container, State, error) {
	var c docker.Container
	s, err := LoadState(m.StatePath)
	if err != nil {
		return nil, c, s, err
	}
	if m.Reason != "" || s.Phase != "ready" || s.Reset != nil || s.ImageChange != nil || s.HostChange != nil || s.PendingStop {
		return nil, c, s, errors.New("terminez d’abord l’installation ou la maintenance Jeedom")
	}
	if instanceID != "" && instanceID != s.ID {
		return nil, c, s, errors.New("l’installation a changé ; rechargez la liste des comptes")
	}
	e, err := m.serviceEngine(ctx)
	if err != nil {
		return nil, c, s, err
	}
	c, err = e.Container(ctx, ContainerName)
	if err == nil {
		err = m.validateContainer(c, s)
	}
	if err == nil {
		err = m.checkStorage(ctx, e, s)
	}
	if err == nil && (!c.State.Running || c.State.Restarting || c.State.Paused) {
		err = errors.New("démarrez Jeedom avant de gérer les mots de passe")
	}
	if _, ok := e.(accountExecutor); err == nil && !ok {
		err = errors.New("commandes du Core Jeedom indisponibles")
	}
	if err != nil {
		e.Close()
		return nil, c, s, err
	}
	return e, c, s, nil
}

func coreUser(ctx context.Context, e Engine, id string, args ...string) ([]byte, error) {
	// Bound the process lifetime inside the container too, even if HTTP stops.
	argv := []string{"timeout", "--signal=KILL", "20s", "php", "/var/www/html/core/php/jeecli.php", "user"}
	return e.(accountExecutor).Exec(ctx, id, append(argv, args...))
}

func listAccounts(ctx context.Context, e Engine, id string) ([]string, error) {
	out, err := coreUser(ctx, e, id, "list")
	if err != nil {
		return nil, errors.New("lecture des comptes impossible ; vérifiez que le Core et sa base sont disponibles")
	}
	users := []string{}
	if len(out) == 0 {
		return users, nil
	}
	for _, login := range strings.Split(strings.TrimSuffix(string(out), "\n"), "\n") {
		login = strings.TrimSuffix(login, "\r")
		if !validLogin(login) || len(users) >= 1000 {
			return nil, errors.New("liste des comptes du Core invalide ou trop volumineuse")
		}
		users = append(users, login)
	}
	return users, nil
}

// Accounts is deliberately separate from Observe: only an explicit UI action
// queries the Core. The shared lock excludes container replacement and resets.
func (m *Manager) Accounts(ctx context.Context) (Accounts, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	l, err := lock.AcquireRead(m.Tasks.LockPath)
	if err != nil {
		return Accounts{}, err
	}
	defer l.Close()
	e, c, s, err := m.accountContainer(ctx, "")
	if err != nil {
		return Accounts{}, err
	}
	defer e.Close()
	users, err := listAccounts(ctx, e, c.ID)
	return Accounts{InstanceID: s.ID, Users: users}, err
}

// ResetPassword returns the secret only to the requesting caller. The task
// stores fixed progress messages, never credentials or untrusted CLI output.
func (m *Manager) ResetPassword(ctx context.Context, request PasswordRequest) (string, error) {
	if err := request.Validate(); err != nil {
		return "", err
	}
	var password string
	_, err := m.Tasks.Run(ctx, "jeedom-password", func(ctx context.Context, p *tasks.Progress) error {
		ctx, cancel := context.WithTimeout(ctx, 55*time.Second)
		defer cancel()
		e, c, _, err := m.accountContainer(ctx, request.InstanceID)
		if err != nil {
			return err
		}
		defer e.Close()
		if err = p.Step("Vérification du compte Jeedom sélectionné"); err != nil {
			return err
		}
		users, err := listAccounts(ctx, e, c.ID)
		if err != nil {
			return err
		}
		if !slices.Contains(users, request.Login) {
			return errors.New("ce compte n’existe plus ; rechargez la liste des comptes")
		}
		secret := make([]byte, 24)
		if _, err = rand.Read(secret); err != nil {
			return errors.New("génération du mot de passe impossible")
		}
		generated := base64.RawURLEncoding.EncodeToString(secret)
		if err = p.Step("Réinitialisation du mot de passe Jeedom"); err != nil {
			return err
		}
		out, err := coreUser(ctx, e, c.ID, "password", request.Login, generated)
		// jeecli can return exit 0 for failures, but success has no output.
		if err != nil || len(out) != 0 {
			return errors.New("réinitialisation non confirmée par le Core ; rechargez les comptes avant de réessayer")
		}
		password = generated
		return nil
	})
	if err != nil {
		return "", err
	}
	return password, nil
}

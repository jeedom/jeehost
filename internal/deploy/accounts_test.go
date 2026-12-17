package deploy

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/jeedom/jeehost/internal/lock"
)

type accountsEngine struct {
	Engine
	users    string
	commands [][]string
	password string
	output   string
	err      error
}

func (e *accountsEngine) Exec(_ context.Context, _ string, argv []string) ([]byte, error) {
	e.commands = append(e.commands, argv)
	if argv[6] == "list" {
		return []byte(e.users), nil
	}
	e.password = argv[8]
	if e.err != nil {
		return nil, errors.New(e.password)
	}
	return []byte(e.output), nil
}

func TestAccountsAndPasswordUseCoreCLIAndNeverPersistPassword(t *testing.T) {
	m, f := fixture(t)
	run(t, m)
	login := "Loïc <admin>;$(test)"
	e := &accountsEngine{Engine: f, users: "admin\n" + login + "\n"}
	m.Engine = func() (Engine, error) { return e, nil }
	m.Observe(context.Background())
	if len(e.commands) != 0 {
		t.Fatal("observation queried accounts")
	}
	report, err := m.Accounts(context.Background())
	if err != nil || len(report.Users) != 2 || report.Users[1] != login {
		t.Fatal(report, err)
	}
	req := PasswordRequest{InstanceID: report.InstanceID, Login: login, Confirm: true}
	password, err := m.ResetPassword(context.Background(), req)
	if err != nil || !regexp.MustCompile(`^[A-Za-z0-9]{5}-[A-Za-z0-9]{5}-[A-Za-z0-9]{5}$`).MatchString(password) || password != e.password || len(e.commands) != 3 || e.commands[2][7] != login {
		t.Fatal("reset failed", err)
	}
	first := password
	password, err = m.ResetPassword(context.Background(), req)
	if err != nil || first == password {
		t.Fatal("password reused", err)
	}
	items, err := m.Tasks.List()
	if err != nil || items[0].Status != "succeeded" {
		t.Fatal(items, err)
	}
	encoded, _ := json.Marshal(items)
	if strings.Contains(string(encoded), first) || strings.Contains(string(encoded), password) {
		t.Fatal("secret in public history")
	}
	files, _ := os.ReadDir(m.Tasks.Dir)
	for _, file := range files {
		data, _ := os.ReadFile(filepath.Join(m.Tasks.Dir, file.Name()))
		if strings.Contains(string(data), password) || strings.Contains(string(data), first) {
			t.Fatal("secret persisted")
		}
	}
}

func TestAccountsRejectUnsafeTargetsAndConcurrentWork(t *testing.T) {
	for _, scenario := range []string{"foreign", "stopped", "paused", "restarting", "foreign-volume", "busy", "changed-instance", "missing-user", "unconfirmed"} {
		t.Run(scenario, func(t *testing.T) {
			m, f := fixture(t)
			run(t, m)
			e := &accountsEngine{Engine: f, users: "admin\n"}
			m.Engine = func() (Engine, error) { return e, nil }
			req := PasswordRequest{InstanceID: stateOf(t, m).ID, Login: "admin", Confirm: true}
			switch scenario {
			case "foreign":
				f.container.Config.Labels = nil
			case "stopped":
				f.container.State.Running = false
			case "paused":
				f.container.State.Paused = true
			case "restarting":
				f.container.State.Restarting = true
			case "foreign-volume":
				v := f.volumes[HTMLVolume]
				v.Labels = nil
				f.volumes[HTMLVolume] = v
			case "busy":
				l, err := lock.Acquire(m.Tasks.LockPath)
				if err != nil {
					t.Fatal(err)
				}
				defer l.Close()
			case "changed-instance":
				req.InstanceID = strings.Repeat("f", 32)
			case "missing-user":
				req.Login = "deleted"
			case "unconfirmed":
				req.Confirm = false
			}
			if password, err := m.ResetPassword(context.Background(), req); err == nil || password != "" || e.password != "" {
				t.Fatal("unsafe reset accepted", err)
			}
			if scenario != "changed-instance" && scenario != "missing-user" && scenario != "unconfirmed" {
				if _, err := m.Accounts(context.Background()); err == nil {
					t.Fatal("unsafe listing accepted")
				}
			}
		})
	}
}

func TestPasswordRejectsCLIExitZeroErrorsAndRedactsFailures(t *testing.T) {
	for _, scenario := range []string{"stdout-error", "exec-error"} {
		m, f := fixture(t)
		run(t, m)
		e := &accountsEngine{Engine: f, users: "admin\n", output: "User admin not found"}
		if scenario == "exec-error" {
			e.err = errors.New("exec failed")
		}
		m.Engine = func() (Engine, error) { return e, nil }
		password, err := m.ResetPassword(context.Background(), PasswordRequest{InstanceID: stateOf(t, m).ID, Login: "admin", Confirm: true})
		if err == nil || password != "" || e.password == "" || strings.Contains(err.Error(), e.password) {
			t.Fatal("failure exposed secret", err)
		}
		items, _ := m.Tasks.List()
		data, _ := json.Marshal(items)
		if strings.Contains(string(data), e.password) {
			t.Fatal("secret in failed task")
		}
	}
}

package deploy

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
)

func TestDockerInstallationDoesNotInstallJeedom(t *testing.T) {
	for _, fails := range []bool{false, true} {
		t.Run(map[bool]string{false: "success", true: "failure"}[fails], func(t *testing.T) {
			m, f := fixture(t)
			called := false
			failure := errors.New("Docker package installation failed")
			m.EnsureDocker = func(ctx context.Context, step func(string) error) error {
				called = true
				if fails {
					return failure
				}
				return step("Docker accessible")
			}
			_, err := m.Tasks.Run(context.Background(), "docker-install", m.InstallDockerWork())
			if !called || fails && !errors.Is(err, failure) || !fails && err != nil {
				t.Fatal(called, err)
			}
			for _, path := range []string{m.StatePath, m.SettingsPath} {
				if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
					t.Fatal("Jeedom file created", path, err)
				}
			}
			if f.pulls != 0 || f.creates != 0 || len(f.volumes) != 0 {
				t.Fatal("Jeedom resources created", f)
			}
		})
	}
}

func TestJeedomInstallationNeverInstallsDocker(t *testing.T) {
	for _, available := range []bool{false, true} {
		m, f := fixture(t)
		m.EnsureDocker = func(context.Context, func(string) error) error {
			t.Error("Jeedom attempted to install Docker")
			return errors.New("unexpected Docker installation")
		}
		if !available {
			f.negotiateErr = errors.New("Docker absent")
		}
		_, err := m.Run(context.Background(), nil)
		if available {
			if err != nil || f.creates != 1 {
				t.Fatal(f.creates, err)
			}
		} else {
			if err == nil || !strings.Contains(err.Error(), "Services") || f.pulls != 0 || f.creates != 0 {
				t.Fatal(f, err)
			}
			if _, err := os.Stat(m.StatePath); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("Jeedom state created without Docker", err)
			}
		}
	}
}

func TestDockerInstallationHonorsReadOnlyReason(t *testing.T) {
	m, _ := fixture(t)
	m.Reason = "Observation seule"
	m.EnsureDocker = func(context.Context, func(string) error) error { t.Error("read-only install"); return nil }
	if _, err := m.Tasks.Run(context.Background(), "docker-install", m.InstallDockerWork()); err == nil || !strings.Contains(err.Error(), m.Reason) {
		t.Fatal(err)
	}
}

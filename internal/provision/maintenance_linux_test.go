package provision

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestMaintenanceAPTPlanAndUpgradeAreConservative(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "etc"), 0700)
	os.WriteFile(filepath.Join(root, "etc/os-release"), []byte("ID=debian\nVERSION_ID=13\n"), 0600)
	var commands []string
	m := Maintainer{Root: root, Run: func(ctx context.Context, name string, args ...string) ([]byte, error) {
		line := name + " " + strings.Join(args, " ")
		commands = append(commands, line)
		if name == "apt-cache" {
			return []byte("release o=Debian,n=trixie,a=stable\nrelease o=Debian-Security,n=trixie-security\nrelease o=Docker,n=trixie"), nil
		}
		if strings.Contains(line, "--simulate") {
			return []byte("Inst bash [5.2] (5.3 Debian:13/stable [amd64])\nConf bash (5.3 Debian:13/stable [amd64])\nInst libfoo:amd64 (1.0 Debian:13/stable [amd64])"), nil
		}
		return nil, nil
	}}
	step := func(string) error { return nil }
	packages, err := m.Check(context.Background(), step)
	if err != nil || !reflect.DeepEqual(packages, []PackageUpdate{{Name: "bash", Version: "5.3"}, {Name: "libfoo:amd64", Version: "1.0"}}) {
		t.Fatal(packages, err)
	}
	if err = m.Upgrade(context.Background(), step); err != nil {
		t.Fatal(err)
	}
	last := commands[len(commands)-1]
	if !strings.Contains(last, "--no-remove upgrade") || !strings.Contains(last, "DPkg::Lock::Timeout=60") || !strings.Contains(last, "--force-confold") {
		t.Fatal(last)
	}
	for _, bad := range []string{"dist-upgrade", "full-upgrade", "autoremove", "reboot", "allow-downgrades", "allow-change-held-packages"} {
		if strings.Contains(strings.Join(commands, "\n"), bad) {
			t.Fatal("unsafe command", commands)
		}
	}
	m.Run = func(context.Context, string, ...string) ([]byte, error) {
		return nil, errors.New("lock contains secret")
	}
	if _, err = m.Check(context.Background(), step); err == nil || strings.Contains(err.Error(), "secret") {
		t.Fatal("APT failure or secret leaked", err)
	}
}

func TestMaintenanceRefusesDifferentDebianDistribution(t *testing.T) {
	for _, policy := range []string{"release o=Debian,n=forky", "release o=Debian,n=trixie\nrelease o=Debian,n=bookworm", "release o=Debian,n=sid", "release o=Docker,n=trixie"} {
		if ValidateAPTPolicy(policy, "trixie") == nil {
			t.Fatal(policy)
		}
	}
	if err := ValidateAPTPolicy("release o=Debian,n=trixie\nrelease o=Debian,n=trixie-updates\nrelease o=Debian Backports,n=trixie-backports", "trixie"); err != nil {
		t.Fatal(err)
	}
}

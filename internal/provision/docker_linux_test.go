package provision

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeedom/jeehost/internal/atomicfile"
)

func setup(t *testing.T, release, packages string) (Installer, *[]string) {
	t.Helper()
	root := t.TempDir()
	if e := atomicfile.Write(filepath.Join(root, "etc/os-release"), []byte("ID=debian\nVERSION_ID="+release+"\n"), 0644); e != nil {
		t.Fatal(e)
	}
	connected := false
	calls := []string{}
	i := Installer{Root: root, FetchKey: func(context.Context) ([]byte, error) { return []byte("test-key"), nil }, Connect: func(context.Context) error {
		if connected {
			return nil
		}
		return errors.New("offline")
	}}
	i.Run = func(ctx context.Context, name string, args ...string) ([]byte, error) {
		calls = append(calls, name+" "+strings.Join(args, " "))
		switch name {
		case "dpkg-query":
			return []byte(packages), nil
		case "gpg":
			return []byte("fpr:::::::::9DC858229FC7DD38854AE2D88D81803C0EBFCD88:\n"), nil
		case "systemctl":
			connected = true
		}
		return nil, nil
	}
	return i, &calls
}
func TestInstallUsesCorrectSuiteAndPinnedVersionWithoutRemoval(t *testing.T) {
	for _, release := range []string{"11", "12", "13"} {
		t.Run(release, func(t *testing.T) {
			i, calls := setup(t, release, "")
			if e := i.Ensure(context.Background(), func(string) error { return nil }); e != nil {
				t.Fatal(e)
			}
			suite, version, _ := EngineVersion(release)
			b, e := os.ReadFile(i.path("/etc/apt/sources.list.d/jeehost-docker.sources"))
			if e != nil || !strings.Contains(string(b), "Suites: "+suite) {
				t.Fatal(string(b), e)
			}
			joined := strings.Join(*calls, "\n")
			if !strings.Contains(joined, "docker-ce="+version) || !strings.Contains(joined, "--no-remove") {
				t.Fatal(joined)
			}
			for _, bad := range []string{"apt-get remove", "allow-downgrades", "get.docker.com"} {
				if strings.Contains(joined, bad) {
					t.Fatal(joined)
				}
			}
		})
	}
}
func TestExistingEngineIsReusedAndConflictingRuntimeIsPreserved(t *testing.T) {
	i, calls := setup(t, "13", "")
	i.Connect = func(context.Context) error { return nil }
	if e := i.Ensure(context.Background(), func(string) error { return nil }); e != nil {
		t.Fatal(e)
	}
	if len(*calls) != 1 || (*calls)[0] != "systemctl enable docker.service" {
		t.Fatal(*calls)
	}
	if _, err := os.Lstat(i.path("/etc/docker/daemon.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("existing engine configuration changed: %v", err)
	}
	for _, packages := range []string{"podman-docker\tinstalled\n", "docker-desktop\tinstalled\n", "moby-engine\thalf-configured\n"} {
		i, calls = setup(t, "13", packages)
		if e := i.Ensure(context.Background(), func(string) error { return nil }); e == nil {
			t.Fatal("conflict ignored")
		}
		if len(*calls) != 1 {
			t.Fatal(*calls)
		}
	}
}

func TestDockerLogDefaultsBeforePackageStartup(t *testing.T) {
	i, _ := setup(t, "13", "")
	path := i.path("/etc/docker/daemon.json")
	if err := atomicfile.Write(path, []byte(`{"data-root":"/srv/docker"}`), 0600); err != nil {
		t.Fatal(err)
	}
	run := i.Run
	checked := false
	i.Run = func(ctx context.Context, name string, args ...string) ([]byte, error) {
		if name == "apt-get" && strings.Contains(strings.Join(args, " "), "docker-ce=") {
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			var settings struct {
				Root   string            `json:"data-root"`
				Driver string            `json:"log-driver"`
				Opts   map[string]string `json:"log-opts"`
			}
			if err := json.Unmarshal(data, &settings); err != nil || settings.Root != "/srv/docker" || settings.Driver != "json-file" || settings.Opts["max-size"] != "10m" || settings.Opts["max-file"] != "3" {
				t.Fatalf("unexpected configuration before Docker installation: %s (%v)", data, err)
			}
			checked = true
		}
		return run(ctx, name, args...)
	}
	if err := i.Ensure(t.Context(), func(string) error { return nil }); err != nil || !checked {
		t.Fatalf("Docker installation was not verified: %v", err)
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("daemon.json permissions changed: %v (%v)", info, err)
	}
}

func TestDockerLogDefaultsPreserveConfiguredDriverAndOptions(t *testing.T) {
	for _, existing := range []string{`{"log-driver":"journald"}`, `{"log-opts":{"max-size":"2m"}}`} {
		i, _ := setup(t, "13", "")
		path := i.path("/etc/docker/daemon.json")
		if err := atomicfile.Write(path, []byte(existing), 0600); err != nil {
			t.Fatal(err)
		}
		if err := i.prepareDockerLogDefaults(); err != nil {
			t.Fatal(err)
		}
		if data, err := os.ReadFile(path); err != nil || string(data) != existing {
			t.Fatalf("changed explicit log policy: %s (%v)", data, err)
		}
	}
}
func TestStoppedInstalledEngineIsStartedWithoutAPT(t *testing.T) {
	i, calls := setup(t, "12", "docker.io\tinstalled\n")
	if e := i.Ensure(context.Background(), func(string) error { return nil }); e != nil {
		t.Fatal(e)
	}
	if len(*calls) != 2 || !strings.Contains((*calls)[1], "enable --now") {
		t.Fatal(*calls)
	}
}

func TestEmptyDockerStorageAllowsInstallation(t *testing.T) {
	i, calls := setup(t, "13", "")
	path := i.path("/var/lib/docker")
	if e := os.MkdirAll(path, 0750); e != nil {
		t.Fatal(e)
	}
	before, e := os.Stat(path)
	if e != nil {
		t.Fatal(e)
	}
	if e = i.Ensure(context.Background(), func(string) error { return nil }); e != nil {
		t.Fatal(e)
	}
	if !strings.Contains(strings.Join(*calls, "\n"), "docker-ce=") {
		t.Fatal("Docker was not installed", *calls)
	}
	after, e := os.Stat(path)
	if e != nil || !os.SameFile(before, after) || before.Mode() != after.Mode() {
		t.Fatal("empty storage directory was replaced or changed", e)
	}
}

func TestExistingDockerStorageDoesNotBlockInstallation(t *testing.T) {
	for _, kind := range []string{"data", "hidden-data", "symlink"} {
		t.Run(kind, func(t *testing.T) {
			i, calls := setup(t, "13", "")
			path := i.path("/var/lib/docker")
			if e := os.MkdirAll(filepath.Dir(path), 0755); e != nil {
				t.Fatal(e)
			}
			dataPath := path
			switch kind {
			case "data", "hidden-data":
				if e := os.Mkdir(path, 0700); e != nil {
					t.Fatal(e)
				}
				dataPath = filepath.Join(path, "engine-id")
				if kind == "hidden-data" {
					dataPath = filepath.Join(path, ".residual")
				}
			case "symlink":
				target := i.path("/old-docker")
				if e := os.Mkdir(target, 0700); e != nil {
					t.Fatal(e)
				}
				if e := os.Symlink(target, path); e != nil {
					t.Fatal(e)
				}
				dataPath = ""
			}
			if dataPath != "" {
				if e := os.WriteFile(dataPath, []byte("existing data"), 0600); e != nil {
					t.Fatal(e)
				}
			}
			before, e := os.Lstat(path)
			if e != nil {
				t.Fatal(e)
			}
			e = i.Ensure(context.Background(), func(string) error { return nil })
			if e != nil {
				t.Fatal(e)
			}
			if !strings.Contains(strings.Join(*calls, "\n"), "docker-ce=") {
				t.Fatal("existing storage prevented installation", *calls)
			}
			after, e := os.Lstat(path)
			if e != nil || !os.SameFile(before, after) {
				t.Fatal("storage path was replaced", e)
			}
			if dataPath != "" {
				b, e := os.ReadFile(dataPath)
				if e != nil || string(b) != "existing data" {
					t.Fatal("existing data modified", e)
				}
			}
		})
	}
}

func TestInvalidKeyIsNotTrusted(t *testing.T) {
	i, _ := setup(t, "13", "")
	base := i.Run
	i.Run = func(ctx context.Context, name string, args ...string) ([]byte, error) {
		if name == "gpg" {
			return []byte("untrusted fingerprint"), nil
		}
		return base(ctx, name, args...)
	}
	if e := i.Ensure(context.Background(), func(string) error { return nil }); e == nil {
		t.Fatal("invalid key accepted")
	}
	if _, e := os.Stat(i.path("/etc/apt/sources.list.d/jeehost-docker.sources")); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("source written before key verification")
	}
}

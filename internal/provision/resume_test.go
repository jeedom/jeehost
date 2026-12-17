package provision

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/jeedom/jeehost/internal/atomicfile"
)

func TestExistingDockerRepositoryIsReused(t *testing.T) {
	for _, file := range []struct{ path, content string }{
		{"/etc/apt/sources.list", "deb https://download.docker.com/linux/debian trixie stable\n"},
		{"/etc/apt/sources.list.d/docker.list", "deb [arch=amd64 signed-by=/etc/apt/keyrings/docker.asc] https://download.docker.com/linux/debian trixie stable\n"},
		{"/etc/apt/sources.list.d/docker.sources", "Types: deb\nURIs: https://download.docker.com/linux/debian\nSuites: trixie\nComponents: stable\nSigned-By: /etc/apt/keyrings/docker.asc\n"},
		{"/etc/apt/sources.list.d/jeehost-docker.sources", "Types: deb\nURIs: https://download.docker.com/linux/debian\nSuites: trixie\nComponents: stable\n"},
	} {
		t.Run(file.path, func(t *testing.T) {
			i, calls := setup(t, "13", "docker-ce-cli\tinstalled\ncontainerd.io\tunpacked\n")
			path := i.path(file.path)
			if e := atomicfile.Write(path, []byte(file.content), 0644); e != nil {
				t.Fatal(e)
			}
			i.FetchKey = func(context.Context) ([]byte, error) { t.Fatal("existing repository key replaced"); return nil, nil }
			if e := i.Ensure(context.Background(), func(string) error { return nil }); e != nil {
				t.Fatal(e)
			}
			b, e := os.ReadFile(path)
			if e != nil || string(b) != file.content {
				t.Fatal("existing repository modified", e)
			}
			if file.path != "/etc/apt/sources.list.d/jeehost-docker.sources" {
				if _, e = os.Stat(i.path("/etc/apt/sources.list.d/jeehost-docker.sources")); !errors.Is(e, os.ErrNotExist) {
					t.Fatal("duplicate repository created", e)
				}
			}
			joined := strings.Join(*calls, "\n")
			if !strings.Contains(joined, "--fix-broken --no-remove --no-install-recommends docker-ce docker-ce-cli containerd.io") || !strings.Contains(joined, "systemctl enable --now docker.service") {
				t.Fatal("partial installation not completed", joined)
			}
		})
	}
}

func TestPartialDockerPackagesAreCompletedWithoutChangingFamily(t *testing.T) {
	for _, tc := range []struct{ packages, want string }{
		{"docker-ce-cli\tinstalled\ncontainerd.io\tinstalled\n", "docker-ce docker-ce-cli containerd.io"},
		{"docker-ce\thalf-configured\n", "docker-ce docker-ce-cli containerd.io"},
		{"docker-ce:arm64\tunpacked\n", "docker-ce docker-ce-cli containerd.io"},
		{"containerd\tinstalled\nrunc\tinstalled\n", "docker.io"},
		{"runc\tinstalled\n", "docker.io"},
		{"docker.io\thalf-configured\n", "docker.io"},
		{"docker-ce\tconfig-files\n", "docker-ce="},
	} {
		t.Run(tc.packages, func(t *testing.T) {
			i, calls := setup(t, "13", tc.packages)
			if e := i.Ensure(context.Background(), func(string) error { return nil }); e != nil {
				t.Fatal(e)
			}
			joined := strings.Join(*calls, "\n")
			if !strings.Contains(joined, "--fix-broken --no-remove --no-install-recommends "+tc.want) {
				t.Fatal(joined)
			}
			if tc.want == "docker.io" {
				if _, e := os.Stat(i.path("/etc/apt/sources.list.d/jeehost-docker.sources")); !errors.Is(e, os.ErrNotExist) {
					t.Fatal("Docker CE repository added for Debian runtime", e)
				}
			}
		})
	}
}

func TestDockerSourcesOnlyConsiderActiveBinaryRepositories(t *testing.T) {
	for _, tc := range []struct {
		path, content string
		want          bool
	}{
		{"docker.list", "# deb https://download.docker.com/linux/debian trixie stable\n", false},
		{"docker.list.bak", "deb https://download.docker.com/linux/debian trixie stable\n", false},
		{"docker.list", "deb-src https://download.docker.com/linux/debian trixie stable\n", false},
		{"docker.list", "deb https://deb.debian.org/debian trixie main # https://download.docker.com/linux/debian\n", false},
		{"docker.sources", "Types: deb\nURIs: https://download.docker.com/linux/debian\nEnabled: no\n", false},
		{"docker.sources", "Types: deb-src\nURIs: https://download.docker.com/linux/debian\n", false},
		{"docker.sources", "Types: deb\nURIs:\n https://download.docker.com/linux/debian\n", true},
		{"docker.sources", "Types: deb\n# comment inside stanza\nURIs: https://download.docker.com/linux/debian\n", true},
		{"docker.sources", "Types: deb\nURIs: https://download.docker.com/linux/debian\nEnabled: no\n\nTypes: deb\nURIs: https://download.docker.com/linux/debian\n", true},
		{"docker.list", "deb https://download.docker.com.evil.invalid/linux/debian trixie stable\n", false},
	} {
		t.Run(tc.path+tc.content, func(t *testing.T) {
			i, _ := setup(t, "13", "")
			if e := atomicfile.Write(i.path("/etc/apt/sources.list.d/"+tc.path), []byte(tc.content), 0644); e != nil {
				t.Fatal(e)
			}
			got, e := i.hasDockerRepository()
			if e != nil || got != tc.want {
				t.Fatalf("got %v, want %v: %v", got, tc.want, e)
			}
		})
	}
}

func TestAPTFailureStopsBeforeStartingDocker(t *testing.T) {
	i, calls := setup(t, "13", "containerd\tinstalled\n")
	base := i.Run
	i.Run = func(ctx context.Context, name string, args ...string) ([]byte, error) {
		b, e := base(ctx, name, args...)
		if name == "apt-get" && hasField(strings.Join(args, " "), "install") {
			return nil, errors.New("APT refuses package removals")
		}
		return b, e
	}
	if e := i.Ensure(context.Background(), func(string) error { return nil }); e == nil {
		t.Fatal("APT failure ignored")
	}
	if strings.Contains(strings.Join(*calls, "\n"), "systemctl") {
		t.Fatal("Docker started after APT failure", *calls)
	}
}

// Package provision prepares a Debian host without replacing existing runtimes.
package provision

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/jeedom/jeehost/internal/atomicfile"
	"github.com/jeedom/jeehost/internal/docker"
	"github.com/jeedom/jeehost/internal/host"
	"github.com/jeedom/jeehost/internal/service"
)

type Runner func(context.Context, string, ...string) ([]byte, error)
type Installer struct {
	Root     string
	Run      Runner
	FetchKey func(context.Context) ([]byte, error)
	Connect  func(context.Context) error
}

func Command(ctx context.Context, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = append(os.Environ(), "DEBIAN_FRONTEND=noninteractive", "LC_ALL=C", "NEEDRESTART_MODE=l")
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	err := cmd.Run()
	if out.Len() > 4<<20 {
		return nil, errors.New("sortie de commande trop volumineuse")
	}
	return out.Bytes(), err
}
func Default() Installer {
	return Installer{Root: "/", Run: Command, FetchKey: fetchKey, Connect: func(ctx context.Context) error {
		c := docker.New("/var/run/docker.sock")
		defer c.Close()
		_, e := c.Negotiate(ctx)
		return e
	}}
}
func fetchKey(ctx context.Context) ([]byte, error) {
	req, _ := http.NewRequestWithContext(ctx, "GET", "https://download.docker.com/linux/debian/gpg", nil)
	r, e := (&http.Client{Timeout: 30 * time.Second}).Do(req)
	if e != nil {
		return nil, errors.New("clé officielle Docker inaccessible")
	}
	defer r.Body.Close()
	b, e := io.ReadAll(io.LimitReader(r.Body, 65537))
	if e != nil || r.StatusCode != 200 || len(b) > 65536 {
		return nil, errors.New("clé officielle Docker invalide")
	}
	return b, nil
}
func EngineVersion(release string) (string, string, error) {
	switch release {
	case "11":
		return "bullseye", "5:29.1.3-1~debian.11~bullseye", nil
	case "12":
		return "bookworm", "5:29.8.2-1~debian.12~bookworm", nil
	case "13":
		return "trixie", "5:29.8.2-1~debian.13~trixie", nil
	}
	return "", "", errors.New("version Debian non prise en charge")
}
func (i Installer) path(path string) string { return filepath.Join(i.Root, path) }
func (i Installer) command(ctx context.Context, timeout time.Duration, name string, args ...string) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if _, e := i.Run(ctx, name, args...); e != nil {
		return fmt.Errorf("%s a échoué ou dépassé son délai ; vérifiez les journaux système et les verrous APT", name)
	}
	return nil
}
func (i Installer) Ensure(ctx context.Context, step func(string) error) error {
	if e := service.CheckInstall(); e != nil && i.Root == "/" {
		return e
	}
	osInfo, e := host.OSRelease(i.path("/etc/os-release"))
	if e != nil {
		return e
	}
	if !host.Supported(osInfo["ID"], osInfo["VERSION_ID"], runtime.GOARCH) {
		return errors.New("hôte Debian 11/12/13 amd64/arm64 requis")
	}
	codename, version, e := EngineVersion(osInfo["VERSION_ID"])
	if e != nil {
		return e
	}
	if osInfo["VERSION_ID"] == "11" {
		if e = step("Debian 11 hors support courant Docker : voie de compatibilité expérimentale, sans prolongation du support de sécurité de l’hôte"); e != nil {
			return e
		}
	}
	probeCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	e = i.Connect(probeCtx)
	cancel()
	if e == nil {
		if e = step("Docker existant compatible réutilisé ; aucune réinstallation"); e != nil {
			return e
		}
		return i.command(ctx, 30*time.Second, "systemctl", "enable", "docker.service")
	}
	packages, e := i.Run(ctx, "dpkg-query", "-W", "-f=${binary:Package}\t${db:Status-Status}\n")
	if e != nil {
		return errors.New("inventaire des paquets indisponible ; aucune installation Docker effectuée")
	}
	installed := map[string]bool{}
	present := map[string]bool{}
	for _, line := range strings.Split(string(packages), "\n") {
		fields := strings.Split(line, "\t")
		if len(fields) != 2 {
			continue
		}
		name := strings.Split(fields[0], ":")[0]
		installed[name] = fields[1] == "installed"
		switch fields[1] {
		case "installed", "unpacked", "half-configured", "half-installed", "triggers-awaited", "triggers-pending":
			present[name] = true
		}
	}
	if installed["docker-ce"] || installed["docker.io"] {
		if e = step("Docker installé mais inaccessible : tentative de démarrage sans remplacement"); e != nil {
			return e
		}
		if e = i.command(ctx, 60*time.Second, "systemctl", "enable", "--now", "docker.service"); e != nil {
			return e
		}
		return i.Connect(ctx)
	}
	for _, name := range []string{"podman-docker", "docker-desktop", "moby-engine"} {
		if present[name] {
			return fmt.Errorf("paquet %s d'un autre moteur déjà présent ; aucun remplacement automatique effectué", name)
		}
	}
	// Complete the existing package family instead of replacing its runtime.
	debianEngine := present["docker.io"] || ((present["containerd"] || present["runc"]) && !present["docker-ce"] && !present["docker-ce-cli"] && !present["containerd.io"])
	existingSource, e := i.hasDockerRepository()
	if e != nil {
		return e
	}
	enginePackages := []string{"docker-ce", "docker-ce-cli", "containerd.io"}
	if debianEngine {
		enginePackages = []string{"docker.io"}
		if e = step("Reprise de l'installation Docker avec les paquets Debian existants ; stockage conservé"); e != nil {
			return e
		}
	} else if existingSource {
		if e = step("Dépôt APT Docker existant réutilisé ; installation complétée sans ajout de dépôt ni purge du stockage"); e != nil {
			return e
		}
	} else {
		if e = i.prepareRepository(ctx, codename, step); e != nil {
			return e
		}
		// Pin fresh installs only. Existing components use the APT candidate so
		// completing an installation cannot force a CLI/containerd downgrade.
		if !present["docker-ce"] && !present["docker-ce-cli"] && !present["containerd.io"] {
			enginePackages = []string{"docker-ce=" + version, "docker-ce-cli=" + version, "containerd.io"}
		}
	}
	if e = step("Installation ou réparation des paquets Docker ; aucune suppression de paquet autorisée"); e != nil {
		return e
	}
	if e = i.command(ctx, 5*time.Minute, "apt-get", "-o", "DPkg::Lock::Timeout=60", "-o", "Acquire::Retries=2", "update"); e != nil {
		return e
	}
	// The packages can start dockerd during installation.
	if e = i.prepareDockerLogDefaults(); e != nil {
		return e
	}
	args := []string{"-o", "DPkg::Lock::Timeout=60", "install", "--yes", "--fix-broken", "--no-remove", "--no-install-recommends"}
	if e = i.command(ctx, 15*time.Minute, "apt-get", append(args, enginePackages...)...); e != nil {
		return e
	}
	if e = i.command(ctx, 60*time.Second, "systemctl", "enable", "--now", "docker.service"); e != nil {
		return e
	}
	return i.Connect(ctx)
}

func (i Installer) prepareDockerLogDefaults() error {
	path := i.path("/etc/docker/daemon.json")
	settings := make(map[string]json.RawMessage)
	mode := os.FileMode(0644)
	info, err := os.Lstat(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			return err
		}
	case err != nil:
		return err
	case info.Mode()&os.ModeSymlink != 0:
		return nil
	case !info.Mode().IsRegular():
		return errors.New("configuration Docker non régulière : /etc/docker/daemon.json")
	default:
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if json.Unmarshal(data, &settings) != nil || settings == nil {
			return errors.New("configuration Docker non valide : /etc/docker/daemon.json")
		}
		if settings["log-driver"] != nil || settings["log-opts"] != nil {
			return nil
		}
		mode = info.Mode().Perm()
	}
	logs := docker.DefaultLogConfig()
	settings["log-driver"], _ = json.Marshal(logs.Type)
	settings["log-opts"], _ = json.Marshal(logs.Config)
	data, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		return err
	}
	return atomicfile.Write(path, append(data, '\n'), mode)
}

func (i Installer) prepareRepository(ctx context.Context, codename string, step func(string) error) error {
	if e := step("Préparation APT et installation des certificats ; aucun paquet supprimé"); e != nil {
		return e
	}
	if e := i.command(ctx, 5*time.Minute, "apt-get", "-o", "DPkg::Lock::Timeout=60", "-o", "Acquire::Retries=2", "update"); e != nil {
		return e
	}
	if e := i.command(ctx, 10*time.Minute, "apt-get", "-o", "DPkg::Lock::Timeout=60", "install", "--yes", "--no-remove", "--no-install-recommends", "ca-certificates", "gnupg"); e != nil {
		return e
	}
	key, e := i.FetchKey(ctx)
	if e != nil {
		return e
	}
	for _, dir := range []string{"/etc/apt/keyrings", "/etc/apt/sources.list.d"} {
		if e = os.MkdirAll(i.path(dir), 0755); e != nil {
			return e
		}
	}
	tmp, e := os.CreateTemp("", "jeehost-docker-key-*")
	if e != nil {
		return e
	}
	defer os.Remove(tmp.Name())
	if _, e = tmp.Write(key); e != nil {
		tmp.Close()
		return e
	}
	tmp.Close()
	fingerprint, e := i.Run(ctx, "gpg", "--batch", "--show-keys", "--with-colons", tmp.Name())
	if e != nil {
		return errors.New("validation de la clé Docker impossible")
	}
	if !strings.Contains(string(fingerprint), "fpr:::::::::9DC858229FC7DD38854AE2D88D81803C0EBFCD88:") {
		return errors.New("empreinte de la clé Docker inattendue ; dépôt non ajouté")
	}
	keyPath := i.path("/etc/apt/keyrings/jeehost-docker.asc")
	if e = writeOwned(keyPath, key); e != nil {
		return e
	}
	content := fmt.Sprintf("Types: deb\nURIs: https://download.docker.com/linux/debian\nSuites: %s\nComponents: stable\nArchitectures: %s\nSigned-By: /etc/apt/keyrings/jeehost-docker.asc\n", codename, runtime.GOARCH)
	if e = writeOwned(i.path("/etc/apt/sources.list.d/jeehost-docker.sources"), []byte(content)); e != nil {
		return e
	}
	return nil
}

// Inspect only source files APT loads, including enabled deb822 stanzas. Never
// rewrite a pre-existing source or add a second signing configuration for it.
func (i Installer) hasDockerRepository() (bool, error) {
	sources, e := filepath.Glob(i.path("/etc/apt/sources.list.d/*"))
	if e != nil {
		return false, e
	}
	sources = append(sources, i.path("/etc/apt/sources.list"))
	for _, path := range sources {
		if path != i.path("/etc/apt/sources.list") && filepath.Ext(path) != ".list" && filepath.Ext(path) != ".sources" {
			continue
		}
		b, e := os.ReadFile(path)
		if errors.Is(e, os.ErrNotExist) {
			continue
		}
		if e != nil {
			return false, e
		}
		if dockerSourceEnabled(string(b), filepath.Ext(path) == ".sources") {
			return true, nil
		}
	}
	return false, nil
}

func dockerSourceEnabled(content string, deb822 bool) bool {
	fields := map[string]string{}
	active := func() bool {
		return strings.ToLower(fields["enabled"]) != "no" && hasField(fields["types"], "deb") && hasDockerURI(fields["uris"])
	}
	last := ""
	for _, raw := range strings.Split(content, "\n") {
		line, _, _ := strings.Cut(raw, "#")
		line = strings.TrimSpace(line)
		if line == "" {
			if strings.TrimSpace(raw) == "" {
				if deb822 && active() {
					return true
				}
				fields = map[string]string{}
				last = ""
			}
			continue
		}
		if !deb822 {
			if strings.HasPrefix(line, "deb ") || strings.HasPrefix(line, "deb\t") {
				if hasDockerURI(line) {
					return true
				}
			}
			continue
		}
		if (raw[0] == ' ' || raw[0] == '\t') && last != "" {
			fields[last] += " " + line
		} else if key, value, ok := strings.Cut(line, ":"); ok {
			last = strings.ToLower(key)
			fields[last] = strings.TrimSpace(value)
		}
	}
	return deb822 && active()
}

func hasField(value, wanted string) bool {
	for _, field := range strings.Fields(value) {
		if field == wanted {
			return true
		}
	}
	return false
}

func hasDockerURI(value string) bool {
	for _, field := range strings.Fields(value) {
		u, e := url.Parse(field)
		if e == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host == "download.docker.com" && strings.TrimRight(u.Path, "/") == "/linux/debian" {
			return true
		}
	}
	return false
}

func writeOwned(path string, data []byte) error {
	previous, e := os.ReadFile(path)
	if e == nil && !bytes.Equal(previous, data) {
		return fmt.Errorf("fichier existant différent conservé : %s", path)
	}
	if e != nil && !errors.Is(e, os.ErrNotExist) {
		return e
	}
	return atomicfile.Write(path, data, 0644)
}

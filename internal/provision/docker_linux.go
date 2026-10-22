// Package provision prepares a Debian host without replacing existing runtimes.
package provision

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/jeedom/jeego/internal/atomicfile"
	"github.com/jeedom/jeego/internal/docker"
	"github.com/jeedom/jeego/internal/host"
	"github.com/jeedom/jeego/internal/service"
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
	cmd.Env = append(os.Environ(), "DEBIAN_FRONTEND=noninteractive")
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
	for _, line := range strings.Split(string(packages), "\n") {
		fields := strings.Split(line, "\t")
		if len(fields) == 2 && fields[1] == "installed" {
			installed[strings.Split(fields[0], ":")[0]] = true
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
	for _, name := range []string{"podman-docker", "containerd", "containerd.io", "runc", "docker-ce-cli", "docker-desktop", "moby-engine"} {
		if installed[name] {
			return fmt.Errorf("paquet %s déjà présent sans moteur Docker accessible ; préparez Docker explicitement, aucun paquet n'a été supprimé", name)
		}
	}
	if e = checkDockerStorage(i.path("/var/lib/docker")); e != nil {
		return e
	}
	// Refuse a second, conflicting Docker repository; never edit a foreign source.
	sources, _ := filepath.Glob(i.path("/etc/apt/sources.list.d/*"))
	sources = append(sources, i.path("/etc/apt/sources.list"))
	ownSource := i.path("/etc/apt/sources.list.d/jeego-docker.sources")
	for _, path := range sources {
		if path == ownSource {
			continue
		}
		b, e := os.ReadFile(path)
		if e != nil && !errors.Is(e, os.ErrNotExist) {
			return e
		}
		if bytes.Contains(b, []byte("download.docker.com")) {
			return errors.New("dépôt APT Docker déjà configuré ; installez le moteur depuis ce dépôt avant de relancer Jeego")
		}
	}
	if e = step("Préparation APT et installation des certificats ; aucun paquet supprimé"); e != nil {
		return e
	}
	if e = i.command(ctx, 5*time.Minute, "apt-get", "-o", "DPkg::Lock::Timeout=60", "-o", "Acquire::Retries=2", "update"); e != nil {
		return e
	}
	if e = i.command(ctx, 10*time.Minute, "apt-get", "-o", "DPkg::Lock::Timeout=60", "install", "--yes", "--no-remove", "--no-install-recommends", "ca-certificates", "gnupg"); e != nil {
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
	tmp, e := os.CreateTemp("", "jeego-docker-key-*")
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
	keyPath := i.path("/etc/apt/keyrings/jeego-docker.asc")
	if e = writeOwned(keyPath, key); e != nil {
		return e
	}
	content := fmt.Sprintf("Types: deb\nURIs: https://download.docker.com/linux/debian\nSuites: %s\nComponents: stable\nArchitectures: %s\nSigned-By: /etc/apt/keyrings/jeego-docker.asc\n", codename, runtime.GOARCH)
	if e = writeOwned(ownSource, []byte(content)); e != nil {
		return e
	}
	if e = step("Installation Docker " + version + " pour " + codename); e != nil {
		return e
	}
	if e = i.command(ctx, 5*time.Minute, "apt-get", "-o", "DPkg::Lock::Timeout=60", "-o", "Acquire::Retries=2", "update"); e != nil {
		return e
	}
	if e = i.command(ctx, 15*time.Minute, "apt-get", "-o", "DPkg::Lock::Timeout=60", "install", "--yes", "--no-remove", "--no-install-recommends", "docker-ce="+version, "docker-ce-cli="+version, "containerd.io"); e != nil {
		return e
	}
	if e = i.command(ctx, 60*time.Second, "systemctl", "enable", "--now", "docker.service"); e != nil {
		return e
	}
	return i.Connect(ctx)
}

// An empty directory contains no Docker state to adopt or migrate. Keep refusing
// residual data and unusual paths when no installed engine has been recognized.
func checkDockerStorage(path string) error {
	info, e := os.Lstat(path)
	if errors.Is(e, os.ErrNotExist) {
		return nil
	}
	if e != nil {
		return fmt.Errorf("inspection du stockage Docker impossible : %w", e)
	}
	if !info.IsDir() {
		return fmt.Errorf("%s n'est pas un dossier normal ; préparez Docker explicitement avant de relancer Jeego, aucun fichier modifié", path)
	}
	entries, e := os.ReadDir(path)
	if e != nil {
		return fmt.Errorf("lecture du stockage Docker impossible : %w", e)
	}
	if len(entries) > 0 {
		return fmt.Errorf("%s contient des données Docker sans moteur reconnu ; installez ou restaurez Docker explicitement avant de relancer Jeego, aucune donnée supprimée", path)
	}
	return nil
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

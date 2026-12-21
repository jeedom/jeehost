package deploy

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const maxCoreArchive = 128 << 20

// Keep the source independent of the installation, including its repository
// settings. Only an exact version from the official Core can be staged.
func downloadCore(ctx context.Context, transport http.RoundTripper, version, dir string) error {
	if len(version) > 128 || !coreVersionPattern.MatchString(version) {
		return errors.New("version du Core invalide")
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Minute)
	defer cancel()
	client := http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	get := func(url string) (io.ReadCloser, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			return nil, err
		}
		resp, err := client.Do(req)
		if err != nil {
			return nil, errors.New("téléchargement du Core impossible, vérifiez l’accès à GitHub")
		}
		if resp.StatusCode == http.StatusOK && resp.ContentLength <= maxCoreArchive {
			return resp.Body, nil
		}
		resp.Body.Close()
		if resp.StatusCode == http.StatusNotFound {
			return nil, os.ErrNotExist
		}
		return nil, fmt.Errorf("téléchargement du Core refusé (HTTP %d)", resp.StatusCode)
	}
	const archives = "https://codeload.github.com/jeedom/core/tar.gz/refs/"
	body, err := get(archives + "tags/" + version)
	// Current stable and release versions are not always tagged. Check the
	// branch before transferring it, and re-check the actual archive below.
	if errors.Is(err, os.ErrNotExist) {
		for _, branch := range []string{"master", "release"} {
			b, e := get("https://raw.githubusercontent.com/jeedom/core/refs/heads/" + branch + "/core/config/version")
			if errors.Is(e, os.ErrNotExist) {
				continue
			}
			if e != nil {
				return e
			}
			data, e := io.ReadAll(io.LimitReader(b, 129))
			b.Close()
			if e != nil {
				return errors.New("lecture de la version publiée impossible")
			}
			if len(data) <= 128 && strings.TrimSpace(string(data)) == version {
				body, err = get(archives + "heads/" + branch)
				break
			}
		}
	}
	if errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("Core %s introuvable sur GitHub. Aucun fichier remplacé. Vérifiez la version ou contactez le support Jeedom", version)
	}
	if err != nil {
		return err
	}
	defer body.Close()
	if err = extractCore(ctx, body, version, dir); err != nil {
		return fmt.Errorf("archive du Core %s refusée, aucun fichier remplacé. Vérifiez la version et l’espace disponible", version)
	}
	return nil
}

// Extract only distributed files into a fresh private directory. No tar
// permissions, links, device nodes, local settings or prebuilt vendor tree.
func extractCore(ctx context.Context, body io.Reader, version, dir string) error {
	invalid := errors.New("archive du Core invalide")
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	compressed := &io.LimitedReader{R: contextReader{ctx, body}, N: maxCoreArchive + 1}
	gz, err := gzip.NewReader(compressed)
	if err != nil {
		return err
	}
	defer gz.Close()
	data := &io.LimitedReader{R: gz, N: (384 << 20) + 1}
	tr := tar.NewReader(data)
	prefix := ""
	for count := 0; ; count++ {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		// Git archives may start with a global PAX comment containing the commit.
		if err == nil && count == 0 && h.Typeflag == tar.TypeXGlobalHeader {
			continue
		}
		if err != nil || count >= 24000 || (h.Typeflag != tar.TypeReg && h.Typeflag != tar.TypeDir) || !localArchiveEntry(h) {
			return invalid
		}
		top, name, ok := strings.Cut(h.Name, "/")
		if !ok || !strings.HasPrefix(top, "core-") || (prefix != "" && top != prefix) {
			return invalid
		}
		prefix = top
		if h.Typeflag == tar.TypeDir {
			continue
		}
		part, _, _ := strings.Cut(name, "/")
		if !filepath.IsLocal(name) || filepath.Clean(name) != name || strings.Contains(name, "\\") {
			return invalid
		}
		if !slices.Contains(coreParts, part) || part == "vendor" || name == configFile {
			continue
		}
		if err := root.MkdirAll(filepath.Dir(name), 0755); err != nil {
			return err
		}
		mode := os.FileMode(0644)
		if h.Mode&0111 != 0 {
			mode = 0755
		}
		f, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
		if err != nil {
			return err
		}
		if err = f.Chmod(mode); err != nil {
			f.Close()
			return err
		}
		_, copyErr := io.Copy(f, tr)
		closeErr := f.Close()
		if copyErr != nil || closeErr != nil {
			return invalid
		}
	}
	// Drain to validate the gzip checksum, even after tar's end marker.
	if _, err = io.Copy(io.Discard, data); err != nil || data.N == 0 || compressed.N == 0 {
		return invalid
	}
	if v, err := readCoreVersion(root); err != nil || v != version {
		return invalid
	}
	for _, name := range []string{"index.php", "core/php/core.inc.php", "core/php/jeeCron.php", "core/class/jeedom.class.php", "install/update.php", "composer.json", "composer.lock"} {
		info, err := root.Lstat(name)
		if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
			return invalid
		}
	}
	// UMask=0077 on the host. Permit www-data to traverse the read-only
	// bind mount, keeping its private parent inaccessible on the host.
	return filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil || !d.IsDir() {
			return err
		}
		return os.Chmod(path, 0755)
	})
}

package update

import (
	"bufio"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const Repository = "jeedom/jeehost"
const TokenPath = "/etc/jeehost/github-token"
const maxArchive = 64 << 20

type Asset struct {
	ID    int64  `json:"id"`
	Name  string `json:"name"`
	Size  int64  `json:"size"`
	State string `json:"state"`
}
type Release struct {
	Tag         string    `json:"tag_name"`
	PublishedAt time.Time `json:"published_at"`
	Draft       bool      `json:"draft"`
	Prerelease  bool      `json:"prerelease"`
	Assets      []Asset   `json:"assets"`
}

type GitHub struct {
	Channel Channel
	token   string
	client  *http.Client
}

func NewGitHub(token string) *GitHub {
	return &GitHub{token: token, client: &http.Client{Timeout: 90 * time.Second, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 {
			return errors.New("trop de redirections")
		}
		if req.URL.Scheme != "https" || req.URL.User != nil {
			return errors.New("redirection non HTTPS refusée")
		}
		// Never forward the repository token to the signed asset CDN URL.
		req.Header.Del("Authorization")
		return nil
	}}}
}

// Token content never enters command arguments, configuration, task logs or UI.
func ReadToken(path string) (string, error) {
	if value := strings.TrimSpace(os.Getenv("JEEHOST_GITHUB_TOKEN")); value != "" {
		if strings.ContainsAny(value, "\r\n") || len(value) > 4096 {
			return "", errors.New("JEEHOST_GITHUB_TOKEN invalide")
		}
		return value, nil
	}
	return ReadTokenFile(path)
}

// ReadTokenFile is used by the web and its detached worker. Both must use the
// same credential source; a transient systemd service does not inherit the UI's environment.
func ReadTokenFile(path string) (string, error) {
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if errors.Is(err, os.ErrNotExist) && path == TokenPath {
		return "", nil
	}
	if err != nil {
		return "", errors.New("fichier de token inaccessible (fichier régulier privé requis)")
	}
	f := os.NewFile(uintptr(fd), path)
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() > 4096 {
		return "", errors.New("le fichier de token doit être régulier, de taille bornée et protégé en 0600")
	}
	b, err := io.ReadAll(io.LimitReader(f, 4097))
	if err != nil {
		return "", errors.New("lecture du token impossible")
	}
	token := strings.TrimSpace(string(b))
	if token == "" || strings.ContainsAny(token, "\r\n") {
		return "", errors.New("fichier de token vide ou invalide")
	}
	return token, nil
}

func (g *GitHub) get(ctx context.Context, path, accept string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.github.com/repos/"+Repository+path, nil)
	if err != nil {
		return nil, errors.New("requête GitHub invalide")
	}
	req.Header.Set("Accept", accept)
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", "jeehost-updater")
	if g.token != "" {
		req.Header.Set("Authorization", "Bearer "+g.token)
	}
	r, err := g.client.Do(req)
	// Do not return url.Error: asset redirects contain signed URL credentials.
	if err != nil {
		return nil, errors.New("accès GitHub impossible (réseau, délai, TLS ou redirection)")
	}
	if r.StatusCode != http.StatusOK {
		r.Body.Close()
		switch r.StatusCode {
		case 404:
			return nil, errors.New("release introuvable : aucune version publiée, ou dépôt privé inaccessible ; fournissez un token GitHub Contents en lecture via /etc/jeehost/github-token ou JEEHOST_GITHUB_TOKEN")
		case 401, 403:
			return nil, errors.New("accès GitHub refusé : vérifiez le token, ses droits Contents en lecture, son autorisation pour l'organisation et la limite de requêtes")
		default:
			return nil, fmt.Errorf("GitHub a renvoyé HTTP %d", r.StatusCode)
		}
	}
	return r, nil
}

func (g *GitHub) Latest(ctx context.Context) (Release, error) {
	if err := g.Channel.Validate(); err != nil {
		return Release{}, err
	}
	if g.Channel == Beta {
		return g.latestIncludingPrereleases(ctx)
	}
	r, err := g.get(ctx, "/releases/latest", "application/vnd.github+json")
	if err != nil {
		return Release{}, err
	}
	defer r.Body.Close()
	b, err := io.ReadAll(io.LimitReader(r.Body, (4<<20)+1))
	if err != nil || len(b) > 4<<20 {
		return Release{}, errors.New("métadonnées GitHub illisibles ou trop volumineuses")
	}
	var release Release
	if json.Unmarshal(b, &release) != nil {
		return release, errors.New("réponse de release GitHub invalide")
	}
	if !strings.HasPrefix(release.Tag, "v") {
		return release, errors.New("tag de release attendu : vX.Y.Z")
	}
	v, err := parseVersion(strings.TrimPrefix(release.Tag, "v"))
	if err != nil {
		return release, fmt.Errorf("version du tag de release GitHub invalide : %w", err)
	}
	if len(v.pre) > 0 || release.Draft || release.Prerelease {
		return release, errors.New("la dernière release doit être publiée et sans marqueur de préversion")
	}
	return release, nil
}

// GitHub lists releases by creation date, not semantic version. Scan every
// page so an older branch's newly published release cannot hide a newer beta.
func (g *GitHub) latestIncludingPrereleases(ctx context.Context) (Release, error) {
	var latest Release
	for page := 1; page <= 10; page++ {
		r, err := g.get(ctx, "/releases?per_page=100&page="+strconv.Itoa(page), "application/vnd.github+json")
		if err != nil {
			return Release{}, err
		}
		b, err := io.ReadAll(io.LimitReader(r.Body, (4<<20)+1))
		r.Body.Close()
		if err != nil || len(b) > 4<<20 {
			return Release{}, errors.New("métadonnées GitHub illisibles ou trop volumineuses")
		}
		var releases []Release
		if json.Unmarshal(b, &releases) != nil {
			return Release{}, errors.New("liste de releases GitHub invalide")
		}
		for _, release := range releases {
			if release.Draft || !strings.HasPrefix(release.Tag, "v") {
				continue
			}
			v := strings.TrimPrefix(release.Tag, "v")
			if _, err := parseVersion(v); err != nil {
				continue
			}
			order, _ := compare(v, strings.TrimPrefix(latest.Tag, "v"))
			if latest.Tag == "" || order > 0 {
				latest = release
			}
		}
		if len(releases) < 100 {
			if latest.Tag == "" {
				return Release{}, errors.New("aucune release stable ou bêta publiée avec un tag vX.Y.Z valide")
			}
			return latest, nil
		}
	}
	return Release{}, errors.New("trop de releases GitHub pour déterminer la dernière version")
}

func asset(release Release, name string, limit int64) (Asset, error) {
	var found Asset
	for _, a := range release.Assets {
		if a.Name == name {
			if found.ID != 0 {
				return found, errors.New("asset GitHub dupliqué")
			}
			found = a
		}
	}
	if found.ID <= 0 || found.State != "uploaded" || found.Size <= 0 || found.Size > limit {
		return found, fmt.Errorf("asset %s absent, incomplet ou trop volumineux", name)
	}
	return found, nil
}

func (g *GitHub) Download(ctx context.Context, a Asset, dest io.Writer, limit int64) error {
	if a.ID <= 0 || a.Size <= 0 || a.Size > limit {
		return errors.New("asset invalide")
	}
	r, err := g.get(ctx, "/releases/assets/"+strconv.FormatInt(a.ID, 10), "application/octet-stream")
	if err != nil {
		return err
	}
	defer r.Body.Close()
	n, err := io.Copy(dest, io.LimitReader(r.Body, limit+1))
	if err != nil {
		return errors.New("téléchargement incomplet")
	}
	if n != a.Size || n > limit {
		return errors.New("taille du téléchargement différente de la release")
	}
	return nil
}

func checksum(data io.Reader, name string) (string, error) {
	s := bufio.NewScanner(data)
	s.Buffer(make([]byte, 1024), 65536)
	found := ""
	for s.Scan() {
		fields := strings.Fields(s.Text())
		if len(fields) == 0 {
			continue
		}
		if len(fields) != 2 {
			return "", errors.New("SHA256SUMS invalide")
		}
		if strings.TrimPrefix(fields[1], "*") != name {
			continue
		}
		if found != "" {
			return "", errors.New("somme de contrôle dupliquée")
		}
		raw, err := hex.DecodeString(fields[0])
		if err != nil || len(raw) != 32 {
			return "", errors.New("somme SHA-256 invalide")
		}
		found = strings.ToLower(fields[0])
	}
	if s.Err() != nil || found == "" {
		return "", errors.New("somme SHA-256 attendue absente ou fichier invalide")
	}
	return found, nil
}

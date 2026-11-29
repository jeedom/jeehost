package docker

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// Manifest identifies a platform manifest, never a local image ID or an index.
type Manifest struct {
	Digest       string `json:"digest"`
	IndexDigest  string `json:"index_digest,omitempty"`
	ConfigDigest string `json:"config_digest"`
	Version      string `json:"version,omitempty"`
}

// MatchesImageID recognizes both Docker image stores. The classic store uses
// the config digest; containerd uses the digest of the manifest or index that
// was pulled. ResolvePlatform has verified these digests and the platform.
// Update availability must still compare platform manifests, not image IDs.
func (m Manifest) MatchesImageID(id string) bool {
	return sha256Digest.MatchString(id) && (id == m.ConfigDigest || id == m.Digest || id == m.IndexDigest)
}

var sha256Digest = regexp.MustCompile(`^sha256:[a-f0-9]{64}$`)
var challengeField = regexp.MustCompile(`([a-z]+)="([^"]*)"`)

type registryReader struct {
	client                                      *http.Client
	host, repository, username, password, token string
	identityToken                               string
	layerSizes                                  map[string]int64
}

// The local Engine can time out before it reports the remote error. Only then
// check the registry endpoint, without credentials, redirects or a background poll.
func confirmRegistryTimeout(ctx context.Context, ref string, failure error) error {
	if !errors.Is(failure, errEngineTimeout) || ctx.Err() != nil {
		return failure
	}
	host, _, ok := strings.Cut(ref, "/")
	if !ok {
		return failure
	}
	if host == "docker.io" {
		host = "registry-1.docker.io"
	}
	probe, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	endpoint := url.URL{Scheme: "https", Host: host, Path: "/v2/"}
	req, err := http.NewRequestWithContext(probe, http.MethodHead, endpoint.String(), nil)
	if err != nil {
		return failure
	}
	client := http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		if ctx.Err() == nil {
			return ErrRegistryUnavailable
		}
		return failure
	}
	res.Body.Close()
	switch res.StatusCode {
	case 502, 503, 504:
		return ErrRegistryUnavailable
	}
	return failure // Even a private registry's auth challenge proves reachability.
}

func (c *Client) ResolvePlatform(ctx context.Context, ref, arch string) (Manifest, error) {
	return c.resolvePlatform(ctx, ref, arch, nil)
}

func (c *Client) resolvePlatform(ctx context.Context, ref, arch string, sizes map[string]int64) (Manifest, error) {
	c, err := c.withRegistryAuth(ctx, ref)
	if err != nil {
		return Manifest{}, err
	}
	host, path, ok := strings.Cut(ref, "/")
	if !ok {
		return Manifest{}, errors.New("référence de registre invalide")
	}
	repository, selector, pinned := strings.Cut(path, "@")
	if !pinned {
		i := strings.LastIndex(path, ":")
		if i < 0 {
			return Manifest{}, errors.New("tag explicite requis")
		}
		repository, selector = path[:i], path[i+1:]
	}
	if host == "docker.io" {
		host = "registry-1.docker.io"
	}
	r := registryReader{client: &http.Client{Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, host: host, repository: repository, layerSizes: sizes}
	if c.Auth != "" {
		b, _ := base64.URLEncoding.DecodeString(c.Auth)
		var auth registryCredentials
		if json.Unmarshal(b, &auth) != nil {
			return Manifest{}, errors.New("identifiants de registre invalides")
		}
		r.username, r.password = auth.Username, auth.Password
		r.identityToken = auth.IdentityToken
	}
	return r.resolve(ctx, selector, arch, 0)
}

func (r *registryReader) get(ctx context.Context, kind, selector string) ([]byte, error) {
	endpoint := "https://" + r.host + "/v2/" + r.repository + "/" + kind + "/" + url.PathEscape(selector)
	for attempt := 0; attempt < 2; attempt++ {
		req, err := http.NewRequestWithContext(ctx, "GET", endpoint, nil)
		if err != nil {
			return nil, errors.New("URL du registre invalide")
		}
		req.Header.Set("Accept", "application/vnd.oci.image.index.v1+json, application/vnd.docker.distribution.manifest.list.v2+json, application/vnd.oci.image.manifest.v1+json, application/vnd.docker.distribution.manifest.v2+json")
		if r.token != "" {
			req.Header.Set("Authorization", "Bearer "+r.token)
		} else if r.username != "" {
			req.SetBasicAuth(r.username, r.password)
		}
		res, err := r.client.Do(req)
		if err != nil {
			return nil, errors.New("registre inaccessible ou délai dépassé")
		}
		if res.StatusCode == 401 && attempt == 0 {
			challenge := res.Header.Get("WWW-Authenticate")
			res.Body.Close()
			if err := r.authorize(ctx, challenge); err != nil {
				return nil, err
			}
			continue
		}
		if kind == "blobs" {
			for redirects := 0; res.StatusCode >= 300 && res.StatusCode < 400 && redirects < 3; redirects++ {
				location, locationErr := res.Location()
				res.Body.Close()
				if locationErr != nil || location.Scheme != "https" || location.User != nil {
					return nil, errors.New("redirection du registre non autorisée")
				}
				redirect, requestErr := http.NewRequestWithContext(ctx, "GET", location.String(), nil)
				if requestErr != nil {
					return nil, errors.New("redirection du registre invalide")
				}
				// A signed blob URL receives no registry password or bearer token.
				res, err = r.client.Do(redirect)
				if err != nil {
					return nil, errors.New("configuration distante inaccessible")
				}
			}
		}
		b, readErr := io.ReadAll(io.LimitReader(res.Body, (4<<20)+1))
		res.Body.Close()
		if res.StatusCode != 200 {
			return nil, fmt.Errorf("contrôle du registre refusé (HTTP %d)", res.StatusCode)
		}
		if readErr != nil || len(b) > 4<<20 {
			return nil, errors.New("réponse du registre invalide ou trop volumineuse")
		}
		if strings.HasPrefix(selector, "sha256:") && fmt.Sprintf("sha256:%x", sha256.Sum256(b)) != selector {
			return nil, errors.New("intégrité du manifeste distant invalide")
		}
		return b, nil
	}
	return nil, errors.New("authentification du registre refusée")
}

func (r *registryReader) authorize(ctx context.Context, challenge string) error {
	if !strings.HasPrefix(strings.ToLower(challenge), "bearer ") {
		return errors.New("authentification du registre non prise en charge")
	}
	fields := map[string]string{}
	for _, match := range challengeField.FindAllStringSubmatch(challenge, -1) {
		fields[match[1]] = match[2]
	}
	u, err := url.Parse(fields["realm"])
	if err != nil || u.Scheme != "https" || u.User != nil || u.Fragment != "" || (u.Host != r.host && !(r.host == "registry-1.docker.io" && u.Host == "auth.docker.io")) {
		return errors.New("serveur d'authentification du registre non autorisé")
	}
	q := u.Query()
	q.Set("service", fields["service"])
	q.Set("scope", "repository:"+r.repository+":pull")
	method := http.MethodGet
	var bodyReader io.Reader
	if r.identityToken != "" {
		form := url.Values{
			"client_id": {"docker"}, "grant_type": {"refresh_token"},
			"refresh_token": {r.identityToken}, "scope": {q.Get("scope")}, "service": {q.Get("service")},
		}
		method, bodyReader = http.MethodPost, strings.NewReader(form.Encode())
	} else {
		u.RawQuery = q.Encode()
	}
	req, _ := http.NewRequestWithContext(ctx, method, u.String(), bodyReader)
	if bodyReader != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	} else if r.username != "" {
		req.SetBasicAuth(r.username, r.password)
	}
	res, err := r.client.Do(req)
	if err != nil {
		return errors.New("authentification du registre inaccessible")
	}
	defer res.Body.Close()
	var body struct {
		Token       string `json:"token"`
		AccessToken string `json:"access_token"`
	}
	if res.StatusCode != 200 || json.NewDecoder(io.LimitReader(res.Body, 65536)).Decode(&body) != nil {
		return errors.New("authentification du registre refusée")
	}
	r.token = body.Token
	if r.token == "" {
		r.token = body.AccessToken
	}
	if r.token == "" {
		return errors.New("jeton du registre absent")
	}
	return nil
}

func (r *registryReader) resolve(ctx context.Context, selector, arch string, depth int) (Manifest, error) {
	b, err := r.get(ctx, "manifests", selector)
	if err != nil {
		return Manifest{}, err
	}
	var doc struct {
		SchemaVersion int `json:"schemaVersion"`
		Manifests     []struct {
			Digest   string
			Platform Platform
		}
		Config struct{ Digest string }
		Layers []struct {
			Digest string
			Size   int64
		}
	}
	if json.Unmarshal(b, &doc) != nil || doc.SchemaVersion != 2 {
		return Manifest{}, errors.New("manifeste distant invalide")
	}
	digest := fmt.Sprintf("sha256:%x", sha256.Sum256(b))
	if len(doc.Manifests) > 0 {
		if depth > 0 {
			return Manifest{}, errors.New("index de manifestes imbriqué non pris en charge")
		}
		selected := ""
		for _, m := range doc.Manifests {
			variant := m.Platform.Variant
			if m.Platform.OS == "linux" && m.Platform.Architecture == arch && (variant == "" || (arch == "arm64" && variant == "v8") || (arch == "amd64" && variant == "v1")) {
				if selected != "" && selected != m.Digest {
					return Manifest{}, errors.New("plusieurs manifestes pour la plateforme ; choix ambigu")
				}
				selected = m.Digest
			}
		}
		if !sha256Digest.MatchString(selected) {
			return Manifest{}, fmt.Errorf("image indisponible pour linux/%s", arch)
		}
		child, err := r.resolve(ctx, selected, arch, depth+1)
		if err != nil {
			return Manifest{}, err
		}
		if child.IndexDigest != "" {
			return Manifest{}, errors.New("index de manifestes imbriqué non pris en charge")
		}
		child.IndexDigest = digest
		return child, nil
	}
	if !sha256Digest.MatchString(doc.Config.Digest) {
		return Manifest{}, errors.New("configuration du manifeste absente")
	}
	config, err := r.get(ctx, "blobs", doc.Config.Digest)
	if err != nil {
		return Manifest{}, err
	}
	var platform struct {
		Platform
		Config struct{ Labels map[string]string }
	}
	if json.Unmarshal(config, &platform) != nil || platform.OS != "linux" || platform.Architecture != arch {
		return Manifest{}, fmt.Errorf("manifeste incompatible avec linux/%s", arch)
	}
	if r.layerSizes != nil && len(doc.Layers) <= 1024 {
		for _, layer := range doc.Layers {
			if layer.Size > 0 && sha256Digest.MatchString(layer.Digest) {
				r.layerSizes[layer.Digest[7:19]] = layer.Size
			}
		}
	}
	return Manifest{Digest: digest, ConfigDigest: doc.Config.Digest, Version: ImageVersion(platform.Config.Labels)}, nil
}

// ImageVersion reads only the OCI version label, never passes arbitrary labels to callers.
func ImageVersion(labels map[string]string) string {
	version := labels["org.opencontainers.image.version"]
	if imageVersionLabel.MatchString(version) {
		return version
	}
	return ""
}

var imageVersionLabel = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.+-]{0,127}$`)

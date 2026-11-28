package docker

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func blobDigest(b []byte) string { return fmt.Sprintf("sha256:%x", sha256.Sum256(b)) }

func TestManifestMatchesOnlyVerifiedDockerImageIdentities(t *testing.T) {
	m := Manifest{Digest: blobDigest([]byte("manifest")), IndexDigest: blobDigest([]byte("index")), ConfigDigest: blobDigest([]byte("config"))}
	for _, id := range []string{m.Digest, m.IndexDigest, m.ConfigDigest} {
		if !m.MatchesImageID(id) {
			t.Fatal("supported Docker image ID rejected", id)
		}
	}
	for _, id := range []string{"", "sha256:invalid", blobDigest([]byte("other"))} {
		if m.MatchesImageID(id) {
			t.Fatal("unverified image ID accepted", id)
		}
	}
	if (Manifest{}).MatchesImageID("") {
		t.Fatal("empty identity accepted")
	}
	m.IndexDigest = ""
	if m.MatchesImageID(blobDigest([]byte("index"))) {
		t.Fatal("index accepted for a direct platform manifest")
	}
}
func TestRegistryResolvesPlatformManifestAndVerifiesContent(t *testing.T) {
	amd := []byte(`{"os":"linux","architecture":"amd64","config":{"Labels":{"org.opencontainers.image.version":"2026.11.3","private":"example"}}}`)
	arm := []byte(`{"os":"linux","architecture":"arm64","variant":"v8"}`)
	manifest := func(config []byte) []byte {
		b, _ := json.Marshal(map[string]any{"schemaVersion": 2, "config": map[string]string{"digest": blobDigest(config)}, "layers": []any{map[string]any{"digest": blobDigest(append([]byte("layer"), config...)), "size": 12345}}})
		return b
	}
	amdManifest, armManifest := manifest(amd), manifest(arm)
	index := func(other string) []byte {
		b, _ := json.Marshal(map[string]any{"schemaVersion": 2, "manifests": []any{map[string]any{"digest": blobDigest(amdManifest), "platform": map[string]string{"os": "linux", "architecture": "amd64"}}, map[string]any{"digest": other, "platform": map[string]string{"os": "linux", "architecture": "arm64", "variant": "v8"}}}})
		return b
	}
	current := index(blobDigest(armManifest))
	corrupt := false
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body []byte
		switch r.URL.Path {
		case "/v2/jeedom/core/manifests/current":
			body = current
		case "/v2/jeedom/core/manifests/" + blobDigest(amdManifest):
			body = amdManifest
		case "/v2/jeedom/core/manifests/" + blobDigest(armManifest):
			body = armManifest
		case "/v2/jeedom/core/blobs/" + blobDigest(amd):
			body = amd
		case "/v2/jeedom/core/blobs/" + blobDigest(arm):
			body = arm
		default:
			http.NotFound(w, r)
			return
		}
		if corrupt && strings.Contains(r.URL.Path, "/blobs/") {
			body = []byte(`{"os":"linux","architecture":"wrong"}`)
		}
		w.Write(body)
	}))
	defer srv.Close()
	r := registryReader{client: srv.Client(), host: strings.TrimPrefix(srv.URL, "https://"), repository: "jeedom/core"}
	for _, arch := range []string{"amd64", "arm64"} {
		r.layerSizes = make(map[string]int64)
		m, err := r.resolve(context.Background(), "current", arch, 0)
		if err != nil {
			t.Fatal(err)
		}
		want := amdManifest
		if arch == "arm64" {
			want = armManifest
		}
		if (arch == "amd64" && m.Version != "2026.11.3") || (arch == "arm64" && m.Version != "") {
			t.Fatal("unexpected OCI image version", m.Version)
		}
		cfg := amd
		if arch == "arm64" {
			cfg = arm
		}
		id := blobDigest(append([]byte("layer"), cfg...))[7:19]
		if len(r.layerSizes) != 1 || r.layerSizes[id] != 12345 {
			t.Fatal("incorrect layer weights", r.layerSizes)
		}
		if m.Digest != blobDigest(want) || m.IndexDigest != blobDigest(current) || m.Digest == m.ConfigDigest {
			t.Fatal("mixed digest kinds", m)
		}
	}
	before, _ := r.resolve(context.Background(), "current", "amd64", 0)
	current = index("sha256:" + strings.Repeat("f", 64))
	after, err := r.resolve(context.Background(), "current", "amd64", 0)
	if err != nil || before.IndexDigest == after.IndexDigest || before.Digest != after.Digest {
		t.Fatal("another platform update affected amd64", before, after, err)
	}
	if _, err = r.resolve(context.Background(), "current", "riscv64", 0); err == nil {
		t.Fatal("unsupported platform accepted")
	}
	corrupt = true
	if _, err = r.resolve(context.Background(), "current", "amd64", 0); err == nil {
		t.Fatal("corrupt config accepted")
	}
}

func TestRegistryBearerAndSignedBlobDoNotLeakCredentials(t *testing.T) {
	config := []byte(`{"os":"linux","architecture":"amd64"}`)
	manifest := []byte(fmt.Sprintf(`{"schemaVersion":2,"config":{"digest":%q}}`, blobDigest(config)))
	var srv *httptest.Server
	tokenCalls, redirectCalls := 0, 0
	srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/token" {
			tokenCalls++
			user, password, ok := r.BasicAuth()
			if !ok || user != "user" || password != "private" {
				t.Error("missing token credentials")
			}
			if r.URL.Query().Get("scope") != "repository:jeedom/core:pull" {
				t.Error("wrong scope")
			}
			fmt.Fprint(w, `{"token":"secret-token"}`)
			return
		}
		if r.URL.Path == "/signed" {
			redirectCalls++
			if r.Header.Get("Authorization") != "" {
				t.Error("credentials leaked to signed URL")
			}
			w.Write(config)
			return
		}
		if r.Header.Get("Authorization") != "Bearer secret-token" {
			w.Header().Set("WWW-Authenticate", `Bearer realm="`+srv.URL+`/token",service="registry"`)
			w.WriteHeader(401)
			return
		}
		if strings.Contains(r.URL.Path, "/blobs/") {
			http.Redirect(w, r, srv.URL+"/signed", 307)
			return
		}
		w.Write(manifest)
	}))
	defer srv.Close()
	client := srv.Client()
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	r := registryReader{client: client, host: strings.TrimPrefix(srv.URL, "https://"), repository: "jeedom/core", username: "user", password: "private"}
	if _, err := r.resolve(context.Background(), "tag", "amd64", 0); err != nil {
		t.Fatal(err)
	}
	if tokenCalls != 1 || redirectCalls != 1 {
		t.Fatal(tokenCalls, redirectCalls)
	}
	for _, challenge := range []string{`Bearer realm="https://untrusted.example/token"`, `Bearer realm="http://localhost/token"`, `Basic realm="x"`} {
		if err := r.authorize(context.Background(), challenge); err == nil {
			t.Fatal("unsafe authentication challenge accepted")
		}
	}
}

func TestRegistryExchangesDockerLoginIdentityToken(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/token" || r.URL.RawQuery != "" || r.Header.Get("Authorization") != "" {
			t.Error("identity token request used the wrong transport")
		}
		if err := r.ParseForm(); err != nil || r.PostForm.Get("grant_type") != "refresh_token" || r.PostForm.Get("refresh_token") != "private-token" || r.PostForm.Get("scope") != "repository:jeedom/core-ui:pull" {
			t.Error("identity token exchange used the wrong credentials or scope")
		}
		fmt.Fprint(w, `{"token":"pull-token"}`)
	}))
	defer srv.Close()
	r := registryReader{
		client: srv.Client(), host: strings.TrimPrefix(srv.URL, "https://"),
		repository: "jeedom/core-ui", identityToken: "private-token",
	}
	if err := r.authorize(context.Background(), `Bearer realm="`+srv.URL+`/token",service="registry"`); err != nil || r.token != "pull-token" {
		t.Fatal("identity token exchange failed", err)
	}
}

func TestRemoveContainerNeverForcesOrRemovesVolumes(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "DELETE" || r.URL.Path != "/v1.47/containers/id" || r.URL.Query().Get("force") != "false" || r.URL.Query().Get("v") != "false" {
			t.Error(r.Method, r.URL)
		}
		w.WriteHeader(204)
	}))
	defer srv.Close()
	c := Client{HTTP: srv.Client(), Base: srv.URL, API: "/v1.47"}
	if err := c.RemoveContainer(context.Background(), "id"); err != nil {
		t.Fatal(err)
	}
}

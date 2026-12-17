package docker

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func testClient(t *testing.T, h http.HandlerFunc) *Client {
	t.Helper()
	s := httptest.NewServer(h)
	t.Cleanup(s.Close)
	return &Client{HTTP: s.Client(), Base: s.URL}
}
func TestAPINegotiation(t *testing.T) {
	for _, tc := range []struct{ max, min, want string }{{"1.55", "1.44", "/v1.47"}, {"1.41", "1.12", "/v1.41"}, {"1.40", "", ""}, {"1.55", "1.48", ""}, {"invalid", "", ""}} {
		t.Run(tc.max+tc.min, func(t *testing.T) {
			c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
				_ = json.NewEncoder(w).Encode(map[string]string{"ApiVersion": tc.max, "MinAPIVersion": tc.min, "Os": "linux"})
			})
			_, e := c.Negotiate(context.Background())
			if (e != nil) != (tc.want == "") || c.API != tc.want {
				t.Fatal(c.API, e)
			}
		})
	}
}
func TestPullStreamErrorsAndSanitizedFailures(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Query().Get("platform") != "linux/arm64" {
			t.Error(r.Method, r.URL)
		}
		_, _ = w.Write([]byte(`{"status":"Downloading"}` + "\n" + `{"error":"private-secret-signed-url"}` + "\n"))
	})
	e := c.Pull(context.Background(), "ghcr.io/jeedom/core@sha256:"+strings.Repeat("a", 64), "arm64", nil)
	if e == nil || strings.Contains(e.Error(), "private-secret") {
		t.Fatal(e)
	}
}
func TestInspectFailureNeverLooksLikeMissingResource(t *testing.T) {
	for _, code := range []int{304, 404, 403, 500} {
		c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(code)
			_, _ = w.Write([]byte("secret from registry"))
		})
		_, e := c.Volume(context.Background(), "v")
		if errors.Is(e, ErrNotFound) != (code == 404) || e == nil || strings.Contains(e.Error(), "secret") {
			t.Fatal(code, e)
		}
	}
}
func TestRegistryCredentialsAreBoundToTheirRegistry(t *testing.T) {
	calls := 0
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.Header.Get("X-Registry-Auth") == "" {
			t.Error("auth missing")
		}
		_, _ = w.Write([]byte(`{"Descriptor":{"Digest":"sha256:a"},"Platforms":[]}`))
	})
	c.Auth = base64.URLEncoding.EncodeToString([]byte(`{"username":"user","password":"secret","serveraddress":"ghcr.io"}`))
	if _, e := c.Resolve(context.Background(), "other.example/repo:tag"); e == nil || calls != 0 {
		t.Fatal("credentials forwarded", e)
	}
	if _, e := c.Resolve(context.Background(), "ghcr.io/jeedom/core:4.6.2"); e != nil || calls != 1 {
		t.Fatal(e)
	}
}

func TestPullUsesDockerLoginOnlyForItsRegistry(t *testing.T) {
	const privateImage = "ghcr.io/jeedom/core-ui:latest"
	for _, name := range []string{"auths", "helper"} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			config := `{"auths":{"ghcr.io":{"auth":"` + base64.StdEncoding.EncodeToString([]byte("user:token")) + `"}}}`
			if name == "helper" {
				t.Setenv("PATH", dir)
				helper := `#!/bin/sh
if [ "$1" = get ] && [ "$(/bin/cat)" = ghcr.io ]; then
    printf '%s\n' '{"Username":"user","Secret":"token"}'
else
    exit 1
fi
`
				if err := os.WriteFile(filepath.Join(dir, "docker-credential-test"), []byte(helper), 0700); err != nil {
					t.Fatal(err)
				}
				config = `{"credHelpers":{"ghcr.io":"test"}}`
			}
			configPath := filepath.Join(dir, "config.json")
			if err := os.WriteFile(configPath, []byte(config), 0600); err != nil {
				t.Fatal(err)
			}
			c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
				header := r.Header.Get("X-Registry-Auth")
				if r.URL.Query().Get("fromImage") != privateImage {
					if header != "" {
						t.Error("registry credentials escaped the target registry request")
					}
					w.Write([]byte(`{}`))
					return
				}
				raw, err := base64.URLEncoding.DecodeString(header)
				var auth registryCredentials
				if err != nil || json.Unmarshal(raw, &auth) != nil || auth.Username != "user" || auth.Password != "token" || auth.ServerAddress != "ghcr.io" {
					t.Error("missing GHCR credentials")
				}
				w.Write([]byte(`{"status":"Already exists"}`))
			})
			c.dockerConfig = configPath
			for _, ref := range []string{privateImage, "redis:7", "other.example/core-ui:latest"} {
				if err := c.Pull(context.Background(), ref, "amd64", nil); err != nil {
					t.Fatal(ref, err)
				}
			}
			if _, err := c.InspectImage(context.Background(), privateImage); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestContainerListUsesSummaryShapeForStorageOwnership(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`[{"Id":"container-id","State":"running","Status":"Up 3 seconds","Image":"registry:2.8.3","Mounts":[{"Type":"volume","Name":"jeehost-jeedom-mysql","Destination":"/var/lib/mysql","RW":true}]}]`))
	})
	items, e := c.Containers(context.Background())
	if e != nil || len(items) != 1 || items[0].ID != "container-id" || items[0].Mounts[0].Name != "jeehost-jeedom-mysql" {
		t.Fatal(items, e)
	}
}

func TestLifecycleAPICallsUseGracefulTimeoutAndBoundedPolicy(t *testing.T) {
	var paths []string
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" {
			t.Error(r.Method)
		}
		paths = append(paths, r.URL.RequestURI())
		if strings.HasSuffix(r.URL.Path, "/update") {
			var body struct{ RestartPolicy RestartPolicy }
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
			}
			if body.RestartPolicy.Name != "on-failure" || body.RestartPolicy.MaximumRetryCount != 3 {
				t.Error(body)
			}
		}
		w.WriteHeader(204)
	})
	c.API = "/v1.41"
	for _, err := range []error{c.Stop(context.Background(), "id"), c.Restart(context.Background(), "id"), c.SetRestartPolicy(context.Background(), "id", RestartPolicy{Name: "on-failure", MaximumRetryCount: 3})} {
		if err != nil {
			t.Fatal(err)
		}
	}
	if strings.Join(paths, ",") != "/v1.41/containers/id/stop?t=90,/v1.41/containers/id/restart?t=90,/v1.41/containers/id/update" {
		t.Fatal(paths)
	}
}

func TestLifecycleAlreadyInRequestedState(t *testing.T) {
	for _, operation := range []struct {
		name, method, path string
		acceptNotModified  bool
		call               func(*Client) error
	}{
		{"start", "POST", "/v1.41/containers/id/start", true, func(c *Client) error { return c.Start(context.Background(), "id") }},
		{"stop", "POST", "/v1.41/containers/id/stop?t=90", true, func(c *Client) error { return c.Stop(context.Background(), "id") }},
		{"restart", "POST", "/v1.41/containers/id/restart?t=90", false, func(c *Client) error { return c.Restart(context.Background(), "id") }},
		{"remove", "DELETE", "/v1.41/containers/id?force=false&v=false", false, func(c *Client) error { return c.RemoveContainer(context.Background(), "id") }},
	} {
		for _, status := range []int{http.StatusNoContent, http.StatusNotModified, http.StatusNotFound, http.StatusConflict, http.StatusInternalServerError} {
			t.Run(operation.name+"/"+http.StatusText(status), func(t *testing.T) {
				calls := 0
				c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
					calls++
					if r.Method != operation.method || r.URL.RequestURI() != operation.path {
						t.Error(r.Method, r.URL)
					}
					w.WriteHeader(status)
				})
				c.API = "/v1.41"
				err := operation.call(c)
				wantError := status >= 300 && !(status == http.StatusNotModified && operation.acceptNotModified)
				if (err != nil) != wantError || errors.Is(err, ErrNotFound) != (status == http.StatusNotFound) || calls != 1 {
					t.Fatalf("status=%d, error=%v, calls=%d", status, err, calls)
				}
			})
		}
	}
}

func TestVolumeDeletionNeverForcesAnInUseVolume(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "DELETE" || r.URL.Path != "/v1.41/volumes/jeehost-jeedom-mysql" || r.URL.Query().Get("force") != "false" {
			t.Error("unsafe volume deletion", r.Method, r.URL)
		}
		w.WriteHeader(409)
	})
	c.API = "/v1.41"
	if err := c.RemoveVolume(context.Background(), "jeehost-jeedom-mysql"); err == nil {
		t.Fatal("busy volume deletion accepted")
	}
}

func TestRegistryConnectivityErrorsInDaemonResponses(t *testing.T) {
	for _, tc := range []struct {
		message string
		want    error
	}{
		{"dial tcp: lookup registry.example: no such host", ErrRegistryDNS},
		{"dial tcp: lookup ghcr.io on 127.0.0.53:53: server misbehaving", ErrRegistryDNS},
		{"tls: failed to verify certificate: x509: certificate has expired or is not yet valid: current time 2026-04-13T19:39:13Z is before 2026-10-08T00:00:00Z", ErrRegistryCertificateNotYetValid},
		{"x509: certificate has expired or is not yet valid: current time 2026-11-29T10:00:00Z is after 2026-10-08T00:00:00Z", nil},
		{"tls: failed to verify certificate: x509: certificate signed by unknown authority", nil},
		{"Get https://private.invalid/?token=secret: i/o timeout", ErrRegistryUnavailable},
		{"unexpected status 503 Service Unavailable", ErrRegistryUnavailable},
		{"unauthorized: authentication required", nil},
		{"manifest unknown", nil},
		{"failed to register layer: no space left on device", nil},
	} {
		c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
			if strings.Contains(r.URL.Path, "/distribution/") {
				w.WriteHeader(500)
				json.NewEncoder(w).Encode(map[string]string{"message": tc.message})
			} else {
				json.NewEncoder(w).Encode(map[string]any{"errorDetail": map[string]string{"message": tc.message}})
			}
		})
		_, resolveErr := c.Resolve(context.Background(), "registry.example/test:v1")
		pullErr := c.pull(context.Background(), "registry.example/test:v1", "arm64", nil)
		for _, err := range []error{resolveErr, pullErr} {
			if err == nil || errors.Is(err, ErrRegistryUnavailable) != (tc.want != nil) || (tc.want != nil && !errors.Is(err, tc.want)) || strings.Contains(err.Error(), "secret") {
				t.Fatalf("%q: %v", tc.message, err)
			}
		}
	}
}

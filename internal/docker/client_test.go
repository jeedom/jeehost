package docker

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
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
	for _, code := range []int{404, 403, 500} {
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

func TestContainerListUsesSummaryShapeForStorageOwnership(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`[{"Id":"container-id","State":"running","Status":"Up 3 seconds","Image":"registry:2.8.3","Mounts":[{"Type":"volume","Name":"jeego-jeedom-mysql","Destination":"/var/lib/mysql","RW":true}]}]`))
	})
	items, e := c.Containers(context.Background())
	if e != nil || len(items) != 1 || items[0].ID != "container-id" || items[0].Mounts[0].Name != "jeego-jeedom-mysql" {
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

func TestVolumeDeletionNeverForcesAnInUseVolume(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "DELETE" || r.URL.Path != "/v1.41/volumes/jeego-jeedom-mysql" || r.URL.Query().Get("force") != "false" {
			t.Error("unsafe volume deletion", r.Method, r.URL)
		}
		w.WriteHeader(409)
	})
	c.API = "/v1.41"
	if err := c.RemoveVolume(context.Background(), "jeego-jeedom-mysql"); err == nil {
		t.Fatal("busy volume deletion accepted")
	}
}

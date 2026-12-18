package update

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBetaSelectsHighestPublishedVersionAcrossPages(t *testing.T) {
	g := NewGitHub("private-token")
	g.Channel = Beta
	calls := 0
	g.client.Transport = transport(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.Path != "/repos/jeedom/jeehost/releases" || r.URL.Query().Get("per_page") != "100" || r.Header.Get("Authorization") != "Bearer private-token" {
			t.Fatal("wrong beta API request", r.URL)
		}
		releases := []Release{{Tag: "v0.3.0-beta.2", Prerelease: true}, {Tag: "v0.2.1"}, {Tag: "v99.0.0", Draft: true}, {Tag: "invalid"}}
		if r.URL.Query().Get("page") == "1" {
			for len(releases) < 100 {
				releases = append(releases, Release{Tag: "v0.1.0"})
			}
		} else {
			releases = []Release{{Tag: "v0.3.0-beta.10", Prerelease: true}, {Tag: "v0.3.0-beta.invalid!"}}
		}
		data, _ := json.Marshal(releases)
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(string(data))), Request: r}, nil
	})
	if release, err := g.Latest(context.Background()); err != nil || release.Tag != "v0.3.0-beta.10" || calls != 2 {
		t.Fatal(release, calls, err)
	}
}

func TestBetaAlsoAcceptsStableAndRejectsEmptyOrMalformedLists(t *testing.T) {
	for _, tc := range []struct{ body, want string }{
		{`[{"tag_name":"v0.3.0-beta.10","prerelease":true},{"tag_name":"v0.3.0"}]`, "v0.3.0"},
		{`[{"tag_name":"v0.2.1"}]`, "v0.2.1"},
		{`[]`, ""}, {`[{"tag_name":"v99.0.0","draft":true}]`, ""}, {`{}`, ""},
	} {
		g := NewGitHub("")
		g.Channel = Beta
		g.client.Transport = transport(func(r *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(tc.body)), Request: r}, nil
		})
		release, err := g.Latest(context.Background())
		if tc.want == "" && err == nil || tc.want != "" && (err != nil || release.Tag != tc.want) {
			t.Fatal(tc.body, release, err)
		}
	}
	g := NewGitHub("")
	g.Channel = "nightly"
	if _, err := g.Latest(context.Background()); err == nil {
		t.Fatal("unknown channel accepted")
	}
}

type transport func(*http.Request) (*http.Response, error)

func (t transport) RoundTrip(r *http.Request) (*http.Response, error) { return t(r) }

func TestPrivateAPIAndAssetRedirectNeverLeaksToken(t *testing.T) {
	g := NewGitHub("private-token")
	g.client.Transport = transport(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Host {
		case "api.github.com":
			if r.Header.Get("Authorization") != "Bearer private-token" {
				t.Error("missing API token")
			}
			if strings.HasSuffix(r.URL.Path, "/latest") {
				return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"tag_name":"v0.1.1","draft":false,"prerelease":false}`)), Request: r}, nil
			}
			if r.Header.Get("Accept") != "application/octet-stream" {
				t.Error("wrong asset accept header")
			}
			return &http.Response{StatusCode: 302, Header: http.Header{"Location": []string{"https://release-assets.githubusercontent.com/signed?secret=cdn-token"}}, Body: io.NopCloser(strings.NewReader("")), Request: r}, nil
		case "release-assets.githubusercontent.com":
			if r.Header.Get("Authorization") != "" {
				t.Error("repository token leaked to CDN")
			}
			return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("asset")), Request: r}, nil
		default:
			t.Fatalf("unexpected host %s", r.URL.Host)
			return nil, nil
		}
	})
	if r, err := g.Latest(context.Background()); err != nil || r.Tag != "v0.1.1" {
		t.Fatal(r, err)
	}
	var dest strings.Builder
	if err := g.Download(context.Background(), Asset{ID: 1, Size: 5}, &dest, 1024); err != nil || dest.String() != "asset" {
		t.Fatal(dest.String(), err)
	}
	req := &http.Request{URL: &url.URL{Scheme: "http", Host: "evil.example"}, Header: make(http.Header)}
	if err := g.client.CheckRedirect(req, []*http.Request{{}}); err == nil {
		t.Fatal("HTTP redirect accepted")
	}
}

func TestGitHubErrorsHideSecretsAndDoNotRequestCredentials(t *testing.T) {
	g := NewGitHub("secret-token")
	g.client.Transport = transport(func(r *http.Request) (*http.Response, error) {
		return nil, errors.New("https://signed.example/?secret=secret-token")
	})
	if _, err := g.Latest(context.Background()); err == nil || strings.Contains(err.Error(), "secret-token") {
		t.Fatal("secret exposed", err)
	}
	for _, status := range []int{401, 403, 404, 429} {
		g.client.Transport = transport(func(r *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("secret-token")), Request: r}, nil
		})
		_, err := g.Latest(context.Background())
		if err == nil || !strings.Contains(err.Error(), "HTTP") || strings.Contains(strings.ToLower(err.Error()), "token") || strings.Contains(err.Error(), "privé") {
			t.Fatal(status, err)
		}
	}
}

func TestRejectDraftAndPrerelease(t *testing.T) {
	for _, body := range []string{`{"tag_name":"v0.1.1","draft":true}`, `{"tag_name":"v0.1.1","prerelease":true}`, `{"tag_name":"v0.1.1-beta.1"}`, `{"tag_name":"not-a-version"}`} {
		g := NewGitHub("")
		g.client.Transport = transport(func(r *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
		})
		if _, err := g.Latest(context.Background()); err == nil {
			t.Fatal("invalid release accepted", body)
		}
	}
}

func TestStableReportsInvalidVersionSeparatelyFromPrerelease(t *testing.T) {
	g := NewGitHub("")
	g.client.Transport = transport(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"tag_name":"v2026.12.01","draft":false,"prerelease":false}`)), Request: r}, nil
	})
	if _, err := g.Latest(context.Background()); err == nil || !strings.Contains(err.Error(), "zéro initial") {
		t.Fatal(err)
	}
}

func TestTokenFilePermissionsAndChecksums(t *testing.T) {
	t.Setenv("JEEHOST_GITHUB_TOKEN", "")
	p := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(p, []byte("test-token\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if token, err := ReadToken(p); err != nil || token != "test-token" {
		t.Fatal("private file not read", err)
	}
	if err := os.Chmod(p, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadToken(p); err == nil {
		t.Fatal("readable token file accepted")
	}
	t.Setenv("JEEHOST_GITHUB_TOKEN", "env-token")
	if token, err := ReadToken(p); err != nil || token != "env-token" {
		t.Fatal("environment token ignored", err)
	}
	for _, input := range []string{"", "bad  archive", strings.Repeat("a", 64) + "  archive\n" + strings.Repeat("b", 64) + "  archive\n"} {
		if _, err := checksum(strings.NewReader(input), "archive"); err == nil {
			t.Fatal("bad checksum list accepted")
		}
	}
}

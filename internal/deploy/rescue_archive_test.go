package deploy

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func coreFixture(t *testing.T, version, extra string) []byte {
	t.Helper()
	var b bytes.Buffer
	gz := gzip.NewWriter(&b)
	w := tar.NewWriter(gz)
	if err := w.WriteHeader(&tar.Header{Typeflag: tar.TypeXGlobalHeader, PAXRecords: map[string]string{"comment": "commit"}}); err != nil {
		t.Fatal(err)
	}
	files := []string{versionFile, "index.php", "core/php/core.inc.php", "core/php/jeeCron.php", "core/class/jeedom.class.php", "install/update.php", "composer.json", "composer.lock", configFile, "plugins/example/run", "vendor/autoload.php"}
	if extra != "" {
		files = append(files, extra)
	}
	for _, name := range files {
		data := "{}"
		if name == versionFile {
			data = version + "\n"
		}
		h := &tar.Header{Name: "core-main/" + name, Mode: 0777, Size: int64(len(data))}
		if name == "link" {
			h.Typeflag = tar.TypeSymlink
			h.Linkname = "index.php"
			h.Size = 0
			data = ""
		}
		if err := w.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(w, data); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

type coreTransport func(*http.Request) (*http.Response, error)

func (f coreTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestDownloadCoreExactVersion(t *testing.T) {
	for _, scenario := range []string{"tag", "master", "release", "unavailable", "changed", "redirect", "invalid"} {
		t.Run(scenario, func(t *testing.T) {
			dir := t.TempDir()
			version := "4.6.2"
			if scenario == "invalid" {
				version = "../master"
			}
			count := 0
			transport := coreTransport(func(req *http.Request) (*http.Response, error) {
				count++
				if req.URL.Scheme != "https" || req.Header.Get("Authorization") != "" {
					t.Fatal(req.URL)
				}
				code := http.StatusOK
				var data []byte
				switch req.URL.Host + req.URL.Path {
				case "codeload.github.com/jeedom/core/tar.gz/refs/tags/4.6.2":
					switch scenario {
					case "tag":
						data = coreFixture(t, version, "")
					case "redirect":
						code = 302
					default:
						code = 404
					}
				case "raw.githubusercontent.com/jeedom/core/refs/heads/master/core/config/version":
					if scenario == "master" || scenario == "changed" {
						data = []byte(version + "\n")
					} else {
						data = []byte("4.6.3")
					}
				case "raw.githubusercontent.com/jeedom/core/refs/heads/release/core/config/version":
					if scenario == "release" {
						data = []byte(version)
					} else {
						data = []byte("4.7.0")
					}
				case "codeload.github.com/jeedom/core/tar.gz/refs/heads/master", "codeload.github.com/jeedom/core/tar.gz/refs/heads/release":
					if scenario == "changed" {
						data = coreFixture(t, "4.6.3", "")
					} else if !strings.HasSuffix(req.URL.Path, "/"+scenario) {
						t.Fatal(req.URL)
					} else {
						data = coreFixture(t, version, "")
					}
				default:
					t.Fatal(req.URL)
				}
				return &http.Response{StatusCode: code, Header: http.Header{"Location": {"https://example.invalid/any"}}, Body: io.NopCloser(bytes.NewReader(data))}, nil
			})
			err := downloadCore(context.Background(), transport, version, dir)
			switch scenario {
			case "tag", "master", "release":
				if err != nil {
					t.Fatal(err)
				}
				for _, ignored := range []string{configFile, "plugins", "vendor"} {
					if _, err := os.Stat(filepath.Join(dir, ignored)); !os.IsNotExist(err) {
						t.Fatal(ignored, err)
					}
				}
			default:
				if err == nil || scenario == "invalid" && count != 0 || scenario == "redirect" && count != 1 {
					t.Fatal(scenario, count, err)
				}
			}
		})
	}
}

func TestCoreArchiveRefusesInvalidContent(t *testing.T) {
	good := coreFixture(t, "4.6.2", "")
	broken := bytes.Clone(good)
	broken[len(broken)-6] ^= 1
	for name, data := range map[string][]byte{"checksum": broken, "truncated": good[:len(good)/2], "parent": coreFixture(t, "4.6.2", "../bad"), "link": coreFixture(t, "4.6.2", "link"), "duplicate": coreFixture(t, "4.6.2", "index.php")} {
		t.Run(name, func(t *testing.T) {
			if err := extractCore(context.Background(), bytes.NewReader(data), "4.6.2", t.TempDir()); err == nil {
				t.Fatal("invalid source accepted")
			}
		})
	}
}

func TestCoreRepairRejectsStaleVersion(t *testing.T) {
	m, f, path := rescueFixture(t)
	putLocal(t, path, configFile, "private")
	// Missing Composer files can be recovered, but not from a different version.
	r := rescueInput(stateOf(t, m), "core")
	r.CoreVersion = "4.6.1"
	if err := tryRescue(m, r); err == nil || !strings.Contains(err.Error(), "version du Core modifiée") || f.stops != 0 {
		t.Fatal(err)
	}
	r.CoreVersion = "../../other"
	if r.Validate() == nil {
		t.Fatal("invalid version")
	}
}

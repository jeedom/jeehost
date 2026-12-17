package docker

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func execFrame(stream byte, text string) []byte {
	header := make([]byte, 8)
	header[0] = stream
	binary.BigEndian.PutUint32(header[4:], uint32(len(text)))
	return append(header, text...)
}

type maintenanceTransport struct{ t *testing.T }

func (tr maintenanceTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	text := `{"Id":"exec-id"}`
	if strings.HasSuffix(r.URL.Path, "/start") {
		deadline, ok := r.Context().Deadline()
		if !ok || time.Until(deadline) < 30*time.Minute || time.Until(deadline) > 31*time.Minute {
			tr.t.Fatal("maintenance did not get its bounded long deadline")
		}
		text = string(append(execFrame(2, "mysql: Deprecated program name. It will be removed in a future release, use '/usr/bin/mariadb' instead\n"), execFrame(1, "JEEHOST_RESTORE_OK")...))
	} else if strings.HasSuffix(r.URL.Path, "/json") {
		text = `{"Running":false,"ExitCode":0}`
	}
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(text)), Header: make(http.Header)}, nil
}

func TestMaintenanceOnlyAllowsKnownMariaDBAliasWarnings(t *testing.T) {
	warning := "mysqldump: Deprecated program name. It will be removed in a future release, use '/usr/bin/mariadb-dump' instead\n"
	for _, extra := range []string{"", "ERROR: import failed\n"} {
		data := append(execFrame(2, warning+extra), execFrame(1, "result")...)
		if _, err := decodeExecOutput(bytes.NewReader(data), false); err == nil {
			t.Fatal("account exec accepted stderr")
		}
		out, err := decodeExecOutput(bytes.NewReader(data), true)
		if extra == "" {
			if err != nil || string(out) != "result" {
				t.Fatal(string(out), err)
			}
		} else if err == nil {
			t.Fatal("maintenance hid an SQL error")
		}
	}
}

func TestExecMaintenanceKeepsLongDeadlineAndOutputValidation(t *testing.T) {
	c := &Client{Base: "http://docker", API: "/v1.47", HTTP: &http.Client{Transport: maintenanceTransport{t}}}
	out, err := c.ExecMaintenance(context.Background(), "managed", []string{"timeout", "1800s", "php"})
	if err != nil || string(out) != "JEEHOST_RESTORE_OK" {
		t.Fatal(string(out), err)
	}
}

func TestExecChecksOutputAndExitWithoutLeakingSecrets(t *testing.T) {
	for _, scenario := range []string{"success", "stderr", "exit", "running", "truncated", "oversized", "empty-id"} {
		t.Run(scenario, func(t *testing.T) {
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/v1.47/containers/managed/exec":
					var body struct {
						AttachStdout, AttachStderr, Tty bool
						User, WorkingDir                string
						Cmd                             []string
					}
					if err := json.NewDecoder(r.Body).Decode(&body); err != nil || !body.AttachStdout || !body.AttachStderr || body.Tty || body.User != "www-data" || body.WorkingDir != "/var/www/html" || strings.Join(body.Cmd, "|") != "php|secret;$(ignored)" {
						t.Error("unsafe exec configuration", err)
					}
					if scenario == "empty-id" {
						io.WriteString(w, `{}`)
					} else {
						io.WriteString(w, `{"Id":"exec-id"}`)
					}
				case "/v1.47/exec/exec-id/start":
					out := execFrame(1, "admin\n")
					if scenario == "stderr" {
						out = execFrame(2, "secret;$(ignored)")
					}
					if scenario == "truncated" {
						out = out[:len(out)-1]
					}
					if scenario == "oversized" {
						out = execFrame(1, strings.Repeat("x", execMaxBytes+1))
					}
					w.Write(out)
				case "/v1.47/exec/exec-id/json":
					json.NewEncoder(w).Encode(map[string]any{"Running": scenario == "running", "ExitCode": map[bool]int{true: 1, false: 0}[scenario == "exit"]})
				default:
					t.Error("unexpected endpoint", r.URL.Path)
					w.WriteHeader(404)
				}
			}))
			defer s.Close()
			c := &Client{Base: s.URL, API: "/v1.47", HTTP: s.Client()}
			out, err := c.Exec(context.Background(), "managed", []string{"php", "secret;$(ignored)"})
			if scenario == "success" {
				if err != nil || string(out) != "admin\n" {
					t.Fatal(string(out), err)
				}
			} else if err == nil || len(out) != 0 || strings.Contains(err.Error(), "secret") {
				t.Fatal("failure/secret not handled", err)
			}
		})
	}
}

func TestExecBoundsEmptyFramesAndRejectsMalformedStreams(t *testing.T) {
	for _, data := range [][]byte{bytes.Repeat(execFrame(1, ""), execMaxBytes), {1, 0, 0}, execFrame(3, "invalid"), {1, 0, 0, 0, 255, 255, 255, 255}} {
		reader := bytes.NewReader(data)
		if _, err := decodeExecOutput(reader, false); err == nil {
			t.Fatal("invalid output accepted")
		}
		if len(data)-reader.Len() > execMaxBytes+1 {
			t.Fatal("wire budget exceeded")
		}
	}
}

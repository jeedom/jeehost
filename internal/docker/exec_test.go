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
)

func execFrame(stream byte, text string) []byte {
	header := make([]byte, 8)
	header[0] = stream
	binary.BigEndian.PutUint32(header[4:], uint32(len(text)))
	return append(header, text...)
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
		if _, err := decodeExec(reader); err == nil {
			t.Fatal("invalid output accepted")
		}
		if len(data)-reader.Len() > execMaxBytes+1 {
			t.Fatal("wire budget exceeded")
		}
	}
}

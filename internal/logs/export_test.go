package logs

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestExportRedactsRecognizableSecrets(t *testing.T) {
	for _, input := range []string{
		`password=super-secret`, `DB_PASSWORD: super-secret`, `{"password":"super-secret with spaces","ok":true}`,
		`['password' => 'super-secret']`, `[password] => super-secret`, `mot de passe : super-secret`,
		`api_key=super-secret&value=42`, `JEEHOST_API_KEY=super-secret`, `access_token: super-secret`,
		`Authorization: Bearer super-secret`, `{"Authorization":"Bearer super-secret"}`,
		`Cookie: session=super-secret; id=123`, `https://user:super-secret@example.org/path`,
		`--password "super-secret with spaces"`, `password="super-secret without closing quote`,
		"-----BEGIN RSA PRIVATE KEY-----\nsuper-secret\n-----END RSA PRIVATE KEY-----",
		"-----BEGIN PRIVATE KEY-----\nsuper-secret\n", `Bearer super-secret`,
	} {
		got := Redact(input)
		if strings.Contains(got, "super-secret") || !strings.Contains(got, masked) {
			t.Fatalf("secret leaked: %q", got)
		}
	}
	for _, email := range []string{"loic+alias@example.fr", "Émilie@exemple.fr", "first.last@sub.example.com"} {
		if got := Redact("contact=" + email + "\nmessage normal"); strings.Contains(got, email) || !strings.Contains(got, "message normal") {
			t.Fatal(got)
		}
	}
	if got := Redact("CPU 12 %\nservice démarré : port 8080\n"); got != "CPU 12 %\nservice démarré : port 8080\n" {
		t.Fatal(got)
	}
}

func TestExportTailAndGzipKeepNewestCompleteLines(t *testing.T) {
	text := "password=" + strings.Repeat("s", ExportMaxBytes) + "\nLAST contact@example.fr\n"
	s, err := ReadTail(context.Background(), strings.NewReader(text), int64(len(text)))
	if err != nil || !s.Truncated || s.Logs != "LAST contact@example.fr\n" {
		t.Fatal(len(s.Logs), s.Truncated, err)
	}
	var compressed bytes.Buffer
	w := gzip.NewWriter(&compressed)
	io.WriteString(w, text)
	w.Close()
	s, err = ReadGzipTail(context.Background(), &compressed)
	if err != nil || !s.Truncated || s.Logs != "LAST contact@example.fr\n" {
		t.Fatal(len(s.Logs), err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err = ReadTail(ctx, strings.NewReader("message"), 7); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestArchiveCapsSanitizedBytesAndRecordsUnavailableSources(t *testing.T) {
	var out bytes.Buffer
	a := NewArchive(&out)
	// Replacement and invalid UTF-8 may expand the input; cap the final bytes.
	suffix := "password=x\nLAST\n" + string([]byte{0xff})
	input := strings.Repeat("\n", ExportMaxBytes-len(suffix)) + suffix
	if err := a.Add("jeedom/logs/test", Snapshot{Logs: input}); err != nil {
		t.Fatal(err)
	}
	a.Missing("hote/docker.log")
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	r, err := zip.NewReader(bytes.NewReader(out.Bytes()), int64(out.Len()))
	if err != nil {
		t.Fatal(err)
	}
	if len(r.File) != 2 {
		t.Fatal(len(r.File))
	}
	for _, file := range r.File {
		f, _ := file.Open()
		data, err := io.ReadAll(f)
		f.Close()
		if err != nil || len(data) > ExportMaxBytes || !utf8.Valid(data) {
			t.Fatal(file.Name, len(data), err)
		}
		if file.Name == "manifest.json" {
			var manifest struct {
				Entries []ExportEntry `json:"journaux"`
			}
			if err = json.Unmarshal(data, &manifest); err != nil || len(manifest.Entries) != 2 || !manifest.Entries[0].Truncated || manifest.Entries[1].Status == "inclus" {
				t.Fatal(string(data), err)
			}
		} else if !bytes.Contains(data, []byte("LAST")) || bytes.Contains(data, []byte("password=x")) {
			t.Fatal("redaction or newest log missing")
		}
	}
	if SafeName("../contact@example.fr\nlog") != "[MASQUÉ]_log" {
		t.Fatal(SafeName("../contact@example.fr\nlog"))
	}
}

func TestArchiveRejectsPathsAndBoundsTotal(t *testing.T) {
	var out bytes.Buffer
	a := NewArchive(&out)
	for _, bad := range []string{"../etc/shadow", "/etc/shadow", "jeedom/../config", `a\b`} {
		if err := a.Add(bad, Snapshot{}); err == nil {
			t.Fatal(bad)
		}
	}
	a.total = ExportMaxTotal - ExportMaxBytes
	if err := a.Add("test.log", Snapshot{Logs: "x"}); !errors.Is(err, ErrExportFull) || !a.Full() {
		t.Fatal(err)
	}
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
}

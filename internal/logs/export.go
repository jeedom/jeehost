package logs

import (
	"archive/zip"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"path"
	"regexp"
	"strings"
	"unicode/utf8"
)

// Decimal Mo, including UTF-8 conversion and redaction, before ZIP compression.
const ExportMaxBytes = 5_000_000
const ExportMaxTotal = 100_000_000
const ExportMaxFiles = 1000

var ErrExportFull = errors.New("limite globale de l’export atteinte (100 Mo ou 1 000 fichiers)")

const masked = "[MASQUÉ]"

var exportRedactors = []struct {
	pattern     *regexp.Regexp
	replacement string
}{
	{regexp.MustCompile(`(?s)-----BEGIN (?:[A-Z0-9]+ )*PRIVATE KEY-----.*?(?:-----END (?:[A-Z0-9]+ )*PRIVATE KEY-----|$)`), masked},
	{regexp.MustCompile(`(?im)(\b(?:proxy-authorization|authorization|cookie|set-cookie)[ \t]*:[ \t]*)[^\r\n]+`), `${1}` + masked},
	{regexp.MustCompile(`(?i)(\b(?:bearer|basic)[ \t]+)[a-z0-9+/=_~.-]+`), `${1}` + masked},
	{regexp.MustCompile(`(?i)([a-z][a-z0-9+.-]*://)[^\s/@]+(?::[^\s/@]*)?@`), `${1}` + masked + `@`},
	{regexp.MustCompile(`(?i)(["'\[]?(?:[a-z0-9_.:-]*(?:password|passwd|passphrase|pwd|secret|token|api[_-]?key|access[_-]?key|private[_-]?key|psk|session[_-]?id|authorization|cookie)|mot[ _-]de[ _-]passe)["'\]]?[ \t]*(?::|=>|=)[ \t]*)(?:"(?:\\.|[^"\\\r\n])*"?|'(?:\\.|[^'\\\r\n])*'?|[^\r\n,&;}\]]+)`), `${1}` + masked},
	{regexp.MustCompile(`(?i)(--(?:password|passwd|passphrase|token|secret|api-key)[ \t]+)(?:"[^"\r\n]*"?|'[^'\r\n]*'?|[^\s]+)`), `${1}` + masked},
	{regexp.MustCompile("(?i)[\\p{L}\\p{N}.!#$%&'*+/=?^_`{|}~-]+@[\\p{L}\\p{N}](?:[\\p{L}\\p{N}.-]*[\\p{L}\\p{N}])?\\.[\\p{L}]{2,}"), masked},
}

// Redact is deliberately best effort: unknown application formats and unlabelled
// secrets cannot be identified reliably. It is applied only to the exported copy.
func Redact(text string) string {
	text = strings.ToValidUTF8(text, "�")
	for _, r := range exportRedactors {
		text = r.pattern.ReplaceAllString(text, r.replacement)
	}
	return text
}

// CompleteTail discards the first partial line, whose missing label could hide
// the fact that its remaining text is a password or another sensitive value.
func CompleteTail(s Snapshot) Snapshot {
	if s.Truncated {
		if i := strings.IndexByte(s.Logs, '\n'); i >= 0 {
			s.Logs = s.Logs[i+1:]
		} else {
			s.Logs = "[Ligne trop longue omise]\n"
		}
	}
	return s
}

type contextWriter struct {
	ctx context.Context
	io.Writer
}

func (w contextWriter) Write(p []byte) (int, error) {
	if err := w.ctx.Err(); err != nil {
		return 0, err
	}
	return w.Writer.Write(p)
}

func ReadTail(ctx context.Context, r io.ReaderAt, size int64) (Snapshot, error) {
	start := max(int64(0), size-ExportMaxBytes)
	b := Buffer{ByteLimit: ExportMaxBytes, LineLimit: -1}
	_, err := io.Copy(contextWriter{ctx, &b}, io.NewSectionReader(r, start, size-start))
	s := b.Snapshot()
	s.Truncated = s.Truncated || start > 0
	return CompleteTail(s), err
}

// Rotated gzip logs are decompressed before masking. Bound expanded input too,
// so a corrupt archive/zip bomb cannot exhaust CPU or disk during an export.
func ReadGzipTail(ctx context.Context, r io.Reader) (Snapshot, error) {
	gz, err := gzip.NewReader(r)
	if err != nil {
		return Snapshot{}, err
	}
	defer gz.Close()
	b := Buffer{ByteLimit: ExportMaxBytes, LineLimit: -1}
	n, err := io.Copy(contextWriter{ctx, &b}, io.LimitReader(gz, ExportMaxTotal+1))
	if err != nil {
		return Snapshot{}, err
	}
	if n > ExportMaxTotal {
		return Snapshot{}, errors.New("journal compressé trop volumineux")
	}
	return CompleteTail(b.Snapshot()), nil
}

// SafeName is a single archive component, never a host path. Mask personal
// information in filenames too, and replace control characters/path separators.
func SafeName(name string) string {
	name = Redact(name)
	name = strings.Map(func(r rune) rune {
		if r < 32 || r == 127 || strings.ContainsRune(`/\:`, r) {
			return '_'
		}
		return r
	}, name)
	if len(name) > 180 {
		name = name[:180]
		for !utf8.ValidString(name) {
			name = name[:len(name)-1]
		}
	}
	if name == "" || name == "." || name == ".." {
		return "journal"
	}
	return name
}

type ExportEntry struct {
	File      string `json:"fichier"`
	Status    string `json:"statut"`
	Bytes     int    `json:"octets,omitempty"`
	Truncated bool   `json:"tronque,omitempty"`
}

// Archive writes only redacted copies to its destination, one file at a time.
// The uncompressed total and entry count also bound disk and manifest usage.
type Archive struct {
	writer  *zip.Writer
	entries []ExportEntry
	total   int
	files   int
	full    bool
}

func NewArchive(w io.Writer) *Archive { return &Archive{writer: zip.NewWriter(w)} }
func (a *Archive) Full() bool         { return a.full }
func (a *Archive) Missing(name string) {
	if len(a.entries) < ExportMaxFiles {
		a.entries = append(a.entries, ExportEntry{File: name, Status: "indisponible ou fichier non sûr/non textuel"})
	}
}
func (a *Archive) Add(name string, s Snapshot) error {
	if a.full {
		return ErrExportFull
	}
	if path.Clean(name) != name || strings.HasPrefix(name, "/") || strings.HasPrefix(name, "../") || strings.Contains(name, `\`) {
		return errors.New("nom d’archive invalide")
	}
	text := Redact(s.Logs)
	if len(text) > ExportMaxBytes {
		text = text[len(text)-ExportMaxBytes:]
		for len(text) > 0 && !utf8.RuneStart(text[0]) {
			text = text[1:]
		}
		s.Truncated = true
	}
	// Reserve room for the small manifest, itself subject to the per-file cap.
	if a.files >= ExportMaxFiles-1 || a.total+len(text) > ExportMaxTotal-ExportMaxBytes {
		a.full = true
		return ErrExportFull
	}
	w, err := a.writer.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Deflate})
	if err != nil {
		return err
	}
	if _, err = io.WriteString(w, text); err != nil {
		return err
	}
	a.entries = append(a.entries, ExportEntry{File: name, Status: "inclus", Bytes: len(text), Truncated: s.Truncated})
	a.files++
	a.total += len(text)
	return nil
}
func (a *Archive) Close() error {
	data, err := json.MarshalIndent(struct {
		Notice  string        `json:"information"`
		Limited bool          `json:"limite_globale_atteinte"`
		Entries []ExportEntry `json:"journaux"`
	}{"Copies uniquement ; originaux inchangés. Maximum 5 Mo par fichier. Mots de passe, jetons, identifiants d’URL et e-mails reconnaissables masqués au mieux : relire avant partage. Fichiers et conteneurs : fin des journaux ; journal système : entrées récentes en premier. Une source inaccessible est signalée sans empêcher les autres exports.", a.full, a.entries}, "", "  ")
	if err != nil {
		return err
	}
	w, err := a.writer.Create("manifest.json")
	if err != nil {
		return err
	}
	if _, err = w.Write(data); err != nil {
		return err
	}
	return a.writer.Close()
}

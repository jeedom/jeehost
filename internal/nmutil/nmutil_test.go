package nmutil

import (
	"errors"
	"regexp"
	"strings"
	"testing"
)

func TestKeyfileEscape(t *testing.T) {
	for in, want := range map[string]string{
		"":             "",
		"Maison":       "Maison",
		" a b ":        "\\sa\\sb\\s",
		`C:\dir`:       `C:\\dir`,
		`\s`:           `\\s`,
		"x\\ y":        "x\\\\\\sy",
		"tab\tligne\n": "tab\tligne\n",
	} {
		if got := KeyfileEscape(in); got != want {
			t.Errorf("%q: %q, attendu %q", in, got, want)
		}
	}
	// Identique à l'ancienne version réseau en deux remplacements successifs.
	sequential := func(s string) string {
		s = strings.ReplaceAll(s, "\\", "\\\\")
		return strings.ReplaceAll(s, " ", "\\s")
	}
	alphabet := []byte{'a', ' ', '\\', 's', '\t'}
	for n := 0; n < 3125; n++ {
		var b []byte
		for v := n; len(b) < 5; v /= len(alphabet) {
			b = append(b, alphabet[v%len(alphabet)])
		}
		if got, want := KeyfileEscape(string(b)), sequential(string(b)); got != want {
			t.Fatalf("%q: %q, attendu %q", b, got, want)
		}
	}
}

func TestNewUUIDIsRandomVersion4(t *testing.T) {
	pattern := regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
	seen := map[string]bool{}
	for i := 0; i < 64; i++ {
		id, err := NewUUID()
		if err != nil || !pattern.MatchString(id) || seen[id] {
			t.Fatal(id, err)
		}
		seen[id] = true
	}
}

func TestLimitedWriterRejectsOversizedWriteWhole(t *testing.T) {
	limit := errors.New("trop volumineux")
	w := &LimitedWriter{Limit: 8, Err: limit}
	if n, err := w.Write([]byte("abcde")); n != 5 || err != nil {
		t.Fatal(n, err)
	}
	if n, err := w.Write([]byte("fghi")); n != 0 || err != limit {
		t.Fatal(n, err)
	}
	if n, err := w.Write([]byte("fgh")); n != 3 || err != nil || w.String() != "abcdefgh" {
		t.Fatal(n, err, w.String())
	}
}

package nmutil

import (
	"errors"
	"os"
	"path/filepath"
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

func TestCheckReversePathFilter(t *testing.T) {
	cases := []struct {
		all, iface string
		want       string
	}{
		{"0", "2", ""},
		{"2", "0", ""},
		{"0", "1", "rp_filter=1"},
		{"1", "2", ""}, // la valeur maximale l’emporte : 2 est souple
		{"1", "0", "rp_filter=1"},
		{"x", "2", "indéterminé"},
		{"", "2", "indéterminé"},
		{"-", "2", "indisponible"},
	}
	for _, c := range cases {
		root := t.TempDir()
		write := func(name, value string) {
			if value == "-" {
				return
			}
			dir := filepath.Join(root, "proc/sys/net/ipv4/conf", name)
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "rp_filter"), []byte(value+"\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		write("all", c.all)
		write("eth0", c.iface)
		err := CheckReversePathFilter(func(p string) string { return filepath.Join(root, p) }, "eth0")
		if c.want == "" && err != nil || c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)) {
			t.Errorf("all=%q eth0=%q : erreur %v, attendu %q", c.all, c.iface, err, c.want)
		}
	}
}

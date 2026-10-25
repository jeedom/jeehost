package auth

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRootAccessWarningNeverChangesOrExposesShadow(t *testing.T) {
	for _, password := range []string{"!", "!!", "*", "!$y$private-hash", "", "$y$private-hash"} {
		t.Run(password, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "shadow")
			contents := "user:$y$other-private-hash:1:0:99999:7:::\nroot:" + password + ":1:0:99999:7:::\n"
			if err := os.WriteFile(path, []byte(contents), 0600); err != nil {
				t.Fatal(err)
			}
			warning := RootAccessWarning(path)
			locked := password == "" || strings.HasPrefix(password, "!") || strings.HasPrefix(password, "*")
			if (warning != "") != locked || locked && !strings.Contains(warning, "sudo passwd root") {
				t.Fatal("incorrect access diagnostic", warning)
			}
			if strings.Contains(warning, "private-hash") {
				t.Fatal("shadow content exposed")
			}
			after, err := os.ReadFile(path)
			if err != nil || string(after) != contents {
				t.Fatal("account changed", err)
			}
		})
	}
}

func TestRootAccessWarningUnavailableAccount(t *testing.T) {
	path := filepath.Join(t.TempDir(), "shadow")
	for _, contents := range []string{"", "user:!:1:0:99999:7:::\n", "root\n", "root:!\n"} {
		if err := os.WriteFile(path, []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
		if warning := RootAccessWarning(path); !strings.Contains(warning, "Impossible de vérifier") {
			t.Fatal(warning)
		}
	}
	if warning := RootAccessWarning(path + "-absent"); !strings.Contains(warning, "Impossible de vérifier") {
		t.Fatal(warning)
	}
}

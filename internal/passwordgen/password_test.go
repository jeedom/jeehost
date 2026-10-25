package passwordgen

import (
	"regexp"
	"strings"
	"testing"
)

func TestGeneratedPasswordsAreGroupedMixedAndDistinct(t *testing.T) {
	format := regexp.MustCompile(`^[A-Za-z0-9]{5}-[A-Za-z0-9]{5}-[A-Za-z0-9]{5}$`)
	seen := map[string]bool{}
	for range 100 {
		password, err := Generate()
		if err != nil {
			t.Fatal("password generation failed", err)
		}
		if !format.MatchString(password) || !strings.ContainsAny(password, "abcdefghijklmnopqrstuvwxyz") || !strings.ContainsAny(password, "ABCDEFGHIJKLMNOPQRSTUVWXYZ") || !strings.ContainsAny(password, "0123456789") {
			t.Fatal("generated password does not meet the format or character requirements")
		}
		if seen[password] {
			t.Fatal("generated password was reused")
		}
		seen[password] = true
	}
}

package update

import (
	"errors"
	"strconv"
	"strings"
)

type version struct {
	numbers [3]uint64
	pre     []string
}

// ValidateVersion applies the same rules to build and release versions as to updates.
func ValidateVersion(text string) error {
	_, err := parseVersion(text)
	return err
}

func parseVersion(text string) (version, error) {
	var v version
	if len(text) > 128 {
		return v, errors.New("version trop longue")
	}
	base, metadata, hasMetadata := strings.Cut(text, "+")
	validID := func(s string) bool {
		if s == "" {
			return false
		}
		for _, c := range s {
			if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-') {
				return false
			}
		}
		return true
	}
	if hasMetadata {
		for _, part := range strings.Split(metadata, ".") {
			if !validID(part) {
				return v, errors.New("métadonnées de version invalides")
			}
		}
	}
	core, pre, hasPre := strings.Cut(base, "-")
	parts := strings.Split(core, ".")
	if len(parts) != 3 {
		return v, errors.New("version attendue : majeure.mineure.correctif")
	}
	for i, p := range parts {
		if p == "" {
			return v, errors.New("version numérique invalide")
		}
		if len(p) > 1 && p[0] == '0' {
			return v, errors.New("zéro initial interdit dans un numéro de version")
		}
		for _, c := range p {
			if c < '0' || c > '9' {
				return v, errors.New("version numérique invalide")
			}
		}
		n, err := strconv.ParseUint(p, 10, 64)
		if err != nil {
			return v, errors.New("version numérique invalide")
		}
		v.numbers[i] = n
	}
	if hasPre {
		v.pre = strings.Split(pre, ".")
		for _, p := range v.pre {
			if !validID(p) || (numeric(p) && len(p) > 1 && p[0] == '0') {
				return v, errors.New("préversion invalide")
			}
		}
	}
	return v, nil
}

func numeric(s string) bool {
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return s != ""
}
func compare(a, b string) (int, error) {
	x, err := parseVersion(a)
	if err != nil {
		return 0, err
	}
	y, err := parseVersion(b)
	if err != nil {
		return 0, err
	}
	for i, n := range x.numbers {
		if n < y.numbers[i] {
			return -1, nil
		}
		if n > y.numbers[i] {
			return 1, nil
		}
	}
	if len(x.pre) == 0 && len(y.pre) > 0 {
		return 1, nil
	}
	if len(y.pre) == 0 && len(x.pre) > 0 {
		return -1, nil
	}
	for i, p := range x.pre {
		if i >= len(y.pre) {
			return 1, nil
		}
		q := y.pre[i]
		if p == q {
			continue
		}
		pn, qn := numeric(p), numeric(q)
		if pn && qn {
			if len(p) < len(q) {
				return -1, nil
			}
			if len(p) > len(q) {
				return 1, nil
			}
		} else if pn != qn {
			if pn {
				return -1, nil
			}
			return 1, nil
		}
		if p < q {
			return -1, nil
		}
		return 1, nil
	}
	if len(x.pre) < len(y.pre) {
		return -1, nil
	}
	return 0, nil
}

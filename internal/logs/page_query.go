package logs

import (
	"encoding/base64"
	"errors"
	"net/url"
)

var ErrInvalidCursor = errors.New("curseur de journal invalide ou expiré")

// PageQuery distinguishes a first page (one empty cursor) from a caller using
// the original snapshot API (no cursor argument).
func PageQuery(query url.Values) ([]string, error) {
	before := query.Get("before")
	if before == "" && !query.Has("before") && query.Get("paged") != "1" {
		return nil, nil
	}
	if len(before) > 768 {
		return nil, ErrInvalidCursor
	}
	if _, err := base64.RawURLEncoding.DecodeString(before); err != nil {
		return nil, ErrInvalidCursor
	}
	return []string{before}, nil
}

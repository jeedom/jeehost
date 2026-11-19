// Package nmutil regroupe les petites primitives communes aux contrôleurs
// réseau et 4G : échappement des keyfiles NetworkManager, identifiants UUID v4
// et capture bornée de la sortie des commandes.
package nmutil

import (
	"crypto/rand"
	"encoding/hex"
	"strings"
)

var keyfileReplacer = strings.NewReplacer("\\", "\\\\", " ", "\\s")

// KeyfileEscape échappe une valeur de chaîne d'un keyfile NetworkManager :
// barres obliques inverses doublées et espaces écrites \s.
func KeyfileEscape(s string) string { return keyfileReplacer.Replace(s) }

// NewUUID renvoie un UUID aléatoire de version 4 (RFC 4122) en minuscules.
func NewUUID() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	b[6] = (b[6] & 15) | 64
	b[8] = (b[8] & 63) | 128
	h := hex.EncodeToString(b)
	return h[:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:], nil
}

// LimitedWriter conserve au plus Limit octets. Une écriture qui dépasserait
// la borne est refusée entièrement avec Err, sans tronquer la sortie déjà lue.
type LimitedWriter struct {
	Limit int
	Err   error
	data  []byte
}

func (w *LimitedWriter) Write(p []byte) (int, error) {
	if len(w.data)+len(p) > w.Limit {
		return 0, w.Err
	}
	w.data = append(w.data, p...)
	return len(p), nil
}

func (w *LimitedWriter) String() string { return string(w.data) }

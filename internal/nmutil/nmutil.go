// Package nmutil regroupe les petites primitives communes aux contrôleurs
// réseau et 4G : échappement des keyfiles NetworkManager, identifiants UUID v4,
// capture bornée de la sortie des commandes et contrôle de rp_filter.
package nmutil

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strconv"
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

// CheckReversePathFilter vérifie que le filtrage IPv4 de retour (rp_filter)
// de « all » et de l'interface n'est pas strict (1), car il ferait échouer les
// tests Internet liés à une interface. Le réseau et la 4G partagent ce contrôle :
// une valeur absente ou illisible est refusée plutôt que supposée souple.
// path convertit un chemin système en chemin réel (racine de test).
func CheckReversePathFilter(path func(string) string, iface string) error {
	filter := 0
	for _, name := range []string{"all", iface} {
		b, err := os.ReadFile(path("/proc/sys/net/ipv4/conf/" + name + "/rp_filter"))
		if err != nil {
			return errors.New("contrôle du filtrage réseau indisponible")
		}
		v, err := strconv.Atoi(strings.TrimSpace(string(b)))
		if err != nil {
			return errors.New("filtrage réseau indéterminé")
		}
		filter = max(filter, v)
	}
	if filter == 1 {
		return fmt.Errorf("%s : le filtrage IPv4 strict (rp_filter=1) empêche les tests Internet ; configurez rp_filter=2 pour all ou l’interface", iface)
	}
	return nil
}

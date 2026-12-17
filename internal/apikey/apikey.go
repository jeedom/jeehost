// Package apikey stores installation credentials outside container images and
// public deployment metadata. Call Ensure only under the deployment task lock.
package apikey

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"os"

	"github.com/jeedom/jeehost/internal/atomicfile"
)

type Credential struct {
	SchemaVersion int    `json:"schema_version"`
	Instance      string `json:"instance"`
	Generation    string `json:"generation"`
	BootID        string `json:"boot_id,omitempty"`
	Key           string `json:"key"`
}

func Load(path string) (Credential, error) {
	var c Credential
	info, err := os.Lstat(path)
	if err != nil {
		return c, err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		return c, errors.New("fichier de clé API privé (0600) requis")
	}
	if err = atomicfile.ReadJSON(path, &c); err != nil {
		return c, errors.New("fichier de clé API illisible ; fichier conservé")
	}
	id, idErr := hex.DecodeString(c.Instance)
	key, keyErr := hex.DecodeString(c.Key)
	if c.SchemaVersion != 1 || idErr != nil || len(id) != 16 || keyErr != nil || len(key) != 32 || !ValidGeneration(c.Generation) || len(c.BootID) > 64 {
		return c, errors.New("fichier de clé API invalide ; fichier conservé")
	}
	return c, nil
}

func ValidGeneration(value string) bool {
	if value == "" {
		return true
	}
	b, err := hex.DecodeString(value)
	return err == nil && len(b) == 16
}

func Ensure(path, instance, generation, bootID string) (Credential, error) {
	c, err := Load(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return Credential{}, err
	}
	if err == nil && c.Instance == instance && c.Generation == generation && c.BootID == bootID {
		return c, nil
	}
	key := make([]byte, 32)
	if _, err = rand.Read(key); err != nil {
		return Credential{}, err
	}
	c = Credential{SchemaVersion: 1, Instance: instance, Generation: generation, BootID: bootID, Key: hex.EncodeToString(key)}
	if err = atomicfile.WriteJSON(path, c); err != nil {
		return Credential{}, err
	}
	return c, nil
}

func (c Credential) Matches(key string) bool {
	return len(key) == 64 && subtle.ConstantTimeCompare([]byte(c.Key), []byte(key)) == 1
}

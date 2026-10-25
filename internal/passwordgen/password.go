// Package passwordgen generates passwords intended to be read or copied by users.
package passwordgen

import (
	"crypto/rand"
	"math/big"
)

// Generate returns three groups of five random alphanumeric characters, joined
// by hyphens. Every password contains lowercase, uppercase and a digit. Rejection
// sampling keeps both character selection and the required mixture unbiased.
func Generate() (string, error) {
	const alphabet = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	limit := big.NewInt(int64(len(alphabet)))
	var password [17]byte
	defer clear(password[:])
	for {
		var lower, upper, digit bool
		for i := range password {
			if i == 5 || i == 11 {
				password[i] = '-'
				continue
			}
			n, err := rand.Int(rand.Reader, limit)
			if err != nil {
				return "", err
			}
			c := alphabet[n.Int64()]
			password[i] = c
			lower = lower || c >= 'a' && c <= 'z'
			upper = upper || c >= 'A' && c <= 'Z'
			digit = digit || c >= '0' && c <= '9'
		}
		if lower && upper && digit {
			return string(password[:]), nil
		}
	}
}

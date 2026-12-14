// Package alias generates opaque random alias local-parts using a CSPRNG.
package alias

import (
	"crypto/rand"
	"errors"
	"math/big"
)

// Generate returns a random string of length n drawn uniformly from charset,
// using crypto/rand. It never uses math/rand.
func Generate(n int, charset string) (string, error) {
	if n <= 0 {
		return "", errors.New("alias: length must be > 0")
	}
	if len(charset) < 2 {
		return "", errors.New("alias: charset must contain at least 2 characters")
	}
	max := big.NewInt(int64(len(charset)))
	b := make([]byte, n)
	for i := range b {
		idx, err := rand.Int(rand.Reader, max)
		if err != nil {
			return "", err
		}
		b[i] = charset[idx.Int64()]
	}
	return string(b), nil
}

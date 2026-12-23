package alias

import (
	"crypto/rand"
	"errors"
	"fmt"
	"math/big"
	"strings"
)

// MaxLocalLen is the RFC 5321 limit on an address local-part.
const MaxLocalLen = 64

// ErrNoPrefix is returned by Readable when nothing usable is left of the
// user's local-part; the caller should fall back to Generate.
var ErrNoPrefix = errors.New("alias: no usable prefix in user name")

// Readable returns a human-readable local-part built from the local-part of
// user and words, choosing at random (crypto/rand) between two forms:
//
//	<prefix>-<word>-<word>   e.g. jean-pomme-radis
//	<prefix>-<word>-<NN>     e.g. jean-pomme-42
//
// The prefix is user's local-part, cut at '+', lower-cased, reduced to
// [a-z0-9._-] and truncated so the result never exceeds MaxLocalLen.
func Readable(user string, words []string) (string, error) {
	if len(words) < 2 {
		return "", errors.New("alias: need at least 2 words")
	}
	longest := 0
	for _, w := range words {
		longest = max(longest, len(w))
	}
	// prefix + "-" + word + "-" + max(word, 2 digits)
	budget := MaxLocalLen - 2 - longest - max(longest, 2)
	prefix := Prefix(user, budget)
	if prefix == "" {
		return "", ErrNoPrefix
	}

	w1, err := pick(words)
	if err != nil {
		return "", err
	}
	form, err := randInt(2)
	if err != nil {
		return "", err
	}
	if form == 0 {
		w2, err := pick(words)
		if err != nil {
			return "", err
		}
		return prefix + "-" + w1 + "-" + w2, nil
	}
	n, err := randInt(100)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%s-%s-%02d", prefix, w1, n), nil
}

// Prefix derives the alias prefix from user (an address or a bare login): the
// part before the last '@', cut at the first '+' (sub-address), lower-cased,
// keeping only [a-z0-9._-], without leading, trailing or repeated dots, and
// truncated to at most maxLen bytes. It may return "".
func Prefix(user string, maxLen int) string {
	local := user
	if at := strings.LastIndex(local, "@"); at >= 0 {
		local = local[:at]
	}
	if plus := strings.IndexByte(local, '+'); plus >= 0 {
		local = local[:plus]
	}
	local = strings.ToLower(local)

	var b strings.Builder
	for i := 0; i < len(local); i++ {
		c := local[i]
		switch {
		case c >= 'a' && c <= 'z', c >= '0' && c <= '9', c == '-', c == '_':
			b.WriteByte(c)
		case c == '.':
			if s := b.String(); s != "" && !strings.HasSuffix(s, ".") {
				b.WriteByte(c)
			}
		}
	}
	p := b.String()
	if maxLen < 0 {
		maxLen = 0
	}
	if len(p) > maxLen {
		p = p[:maxLen]
	}
	return strings.TrimRight(p, ".")
}

func pick(words []string) (string, error) {
	i, err := randInt(len(words))
	if err != nil {
		return "", err
	}
	return words[i], nil
}

func randInt(n int) (int, error) {
	v, err := rand.Int(rand.Reader, big.NewInt(int64(n)))
	if err != nil {
		return 0, err
	}
	return int(v.Int64()), nil
}

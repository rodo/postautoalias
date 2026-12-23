// Package wordlist provides the word list, embedded at build time, used to
// build readable aliases. The default list is fr.txt (French common nouns);
// building with `-tags customwords` embeds custom.txt instead (see the
// Makefile's WORDS variable).
package wordlist

import (
	"fmt"
	"strings"
	"sync"
)

// MinLen and MaxLen bound the length of every word in the list.
const (
	MinLen = 3
	MaxLen = 6
)

// Words returns the embedded list, parsed and validated once.
var Words = sync.OnceValues(func() ([]string, error) { return Parse(raw) })

// Parse reads one word per line. Blank lines and lines starting with '#' are
// ignored; duplicates are dropped. Every word must be MinLen..MaxLen lowercase
// ASCII letters, and at least two distinct words are required.
func Parse(s string) ([]string, error) {
	seen := make(map[string]bool)
	var words []string
	for i, line := range strings.Split(s, "\n") {
		w := strings.TrimSpace(line)
		if w == "" || strings.HasPrefix(w, "#") {
			continue
		}
		if !valid(w) {
			return nil, fmt.Errorf("wordlist: line %d: %q is not %d-%d lowercase ASCII letters", i+1, w, MinLen, MaxLen)
		}
		if !seen[w] {
			seen[w] = true
			words = append(words, w)
		}
	}
	if len(words) < 2 {
		return nil, fmt.Errorf("wordlist: need at least 2 words, got %d", len(words))
	}
	return words, nil
}

func valid(w string) bool {
	if len(w) < MinLen || len(w) > MaxLen {
		return false
	}
	for i := 0; i < len(w); i++ {
		if w[i] < 'a' || w[i] > 'z' {
			return false
		}
	}
	return true
}

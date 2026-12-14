package alias

import (
	"strings"
	"testing"
)

func TestGenerateLengthAndCharset(t *testing.T) {
	const charset = "abc123"
	for _, n := range []int{1, 8, 32} {
		got, err := Generate(n, charset)
		if err != nil {
			t.Fatalf("Generate(%d): unexpected error: %v", n, err)
		}
		if len(got) != n {
			t.Errorf("Generate(%d): length = %d, want %d", n, len(got), n)
		}
		for _, r := range got {
			if !strings.ContainsRune(charset, r) {
				t.Errorf("Generate(%d): produced %q outside charset", n, r)
			}
		}
	}
}

func TestGenerateInvalidArgs(t *testing.T) {
	if _, err := Generate(0, "abc"); err == nil {
		t.Error("Generate(0): expected error, got nil")
	}
	if _, err := Generate(-5, "abc"); err == nil {
		t.Error("Generate(-5): expected error, got nil")
	}
	if _, err := Generate(8, "a"); err == nil {
		t.Error("Generate with 1-char charset: expected error, got nil")
	}
}

func TestGenerateIsRandom(t *testing.T) {
	const charset = "abcdefghijklmnopqrstuvwxyz0123456789"
	seen := make(map[string]struct{})
	for i := 0; i < 100; i++ {
		got, err := Generate(12, charset)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		seen[got] = struct{}{}
	}
	// With 36^12 possibilities, 100 draws colliding would be astronomically
	// unlikely; anything less than 100 distinct values signals a broken RNG.
	if len(seen) != 100 {
		t.Errorf("expected 100 distinct values, got %d", len(seen))
	}
}

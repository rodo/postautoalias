package store

import (
	"regexp"
	"testing"

	"github.com/rodo/postautoalias/internal/config"
)

var (
	readableRE = regexp.MustCompile(`^jean-[a-z]{3,6}-([a-z]{3,6}|[0-9]{2})$`)
	randomRE   = regexp.MustCompile(`^[a-z0-9]{8}$`)
)

func testConfig(mode string) *config.Config {
	c := &config.Config{}
	c.Alias.Mode = mode
	c.Alias.Length = 8
	c.Alias.Charset = "abcdefghijklmnopqrstuvwxyz0123456789"
	c.Alias.MaxAttempts = 3
	return c
}

func TestCandidateRandomMode(t *testing.T) {
	s := New(nil, testConfig(config.ModeRandom))
	for attempt := 0; attempt < 6; attempt++ {
		got, err := s.candidate(attempt, "jean@exemple.com")
		if err != nil {
			t.Fatal(err)
		}
		if !randomRE.MatchString(got) {
			t.Fatalf("attempt %d: %q is not an opaque random alias", attempt, got)
		}
	}
}

func TestCandidateWordModeFallsBackAfterMaxAttempts(t *testing.T) {
	s := New(nil, testConfig(config.ModeWord))
	for attempt := 0; attempt < 6; attempt++ {
		got, err := s.candidate(attempt, "Jean+tag@exemple.com")
		if err != nil {
			t.Fatal(err)
		}
		re := readableRE
		if attempt >= 3 { // max_attempts readable tries, then random
			re = randomRE
		}
		if !re.MatchString(got) {
			t.Fatalf("attempt %d: %q does not match %s", attempt, got, re)
		}
	}
}

func TestCandidateWordModeNoPrefixFallsBack(t *testing.T) {
	s := New(nil, testConfig(config.ModeWord))
	got, err := s.candidate(0, "+tag@exemple.com")
	if err != nil {
		t.Fatal(err)
	}
	if !randomRE.MatchString(got) {
		t.Fatalf("%q is not an opaque random alias", got)
	}
}

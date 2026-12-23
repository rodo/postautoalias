package alias

import (
	"errors"
	"regexp"
	"strings"
	"testing"
)

func TestPrefix(t *testing.T) {
	tests := []struct {
		user string
		max  int
		want string
	}{
		{"jean@exemple.com", 50, "jean"},
		{"Jean.Dupont@exemple.com", 50, "jean.dupont"},
		{"jean+news@exemple.com", 50, "jean"},
		{"jean-pierre_x@exemple.com", 50, "jean-pierre_x"},
		{"jean", 50, "jean"},
		{".jean..dupont.@x", 50, "jean.dupont"},
		{"jé\"an!@x", 50, "jan"},
		{"jean.dupont@x", 5, "jean"}, // truncated to "jean." then trailing dot removed
		{"abcdefgh@x", 3, "abc"},
		{"+tag@x", 50, ""},
		{"@x", 50, ""},
		{"é@x", 50, ""},
		{"jean@x", -1, ""},
	}
	for _, tt := range tests {
		if got := Prefix(tt.user, tt.max); got != tt.want {
			t.Errorf("Prefix(%q, %d) = %q, want %q", tt.user, tt.max, got, tt.want)
		}
	}
}

var readableRE = regexp.MustCompile(`^jean-(pomme|radis)-(pomme|radis|[0-9]{2})$`)

func TestReadableForms(t *testing.T) {
	words := []string{"pomme", "radis"}
	var twoWords, digits int
	for i := 0; i < 400; i++ {
		a, err := Readable("jean@exemple.com", words)
		if err != nil {
			t.Fatal(err)
		}
		m := readableRE.FindStringSubmatch(a)
		if m == nil {
			t.Fatalf("unexpected alias %q", a)
		}
		if m[2] == "pomme" || m[2] == "radis" {
			twoWords++
		} else {
			digits++
		}
	}
	if twoWords == 0 || digits == 0 {
		t.Fatalf("both forms expected: twoWords=%d digits=%d", twoWords, digits)
	}
}

func TestReadableMaxLength(t *testing.T) {
	user := strings.Repeat("a", 200) + "@exemple.com"
	words := []string{"abcdef", "ghijkl"}
	for i := 0; i < 50; i++ {
		a, err := Readable(user, words)
		if err != nil {
			t.Fatal(err)
		}
		if len(a) > MaxLocalLen {
			t.Fatalf("len(%q) = %d > %d", a, len(a), MaxLocalLen)
		}
	}
}

func TestReadableErrors(t *testing.T) {
	if _, err := Readable("+x@exemple.com", []string{"pomme", "radis"}); !errors.Is(err, ErrNoPrefix) {
		t.Fatalf("err = %v, want ErrNoPrefix", err)
	}
	if _, err := Readable("jean@x", []string{"pomme"}); err == nil {
		t.Fatal("want error with a single word")
	}
}

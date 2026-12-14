package mailer

import (
	"strings"
	"testing"
)

func TestBuildArgsInsertsOptionTerminator(t *testing.T) {
	args, err := buildArgs("bot@exemple.com", []string{"jean@exemple.com"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := []string{"-f", "bot@exemple.com", "--", "jean@exemple.com"}
	if strings.Join(args, " ") != strings.Join(want, " ") {
		t.Fatalf("args = %v, want %v", args, want)
	}
}

// A recipient beginning with '-' must land after "--" so sendmail never reads
// it as an option (argument injection, CWE-88).
func TestBuildArgsRecipientLookingLikeFlag(t *testing.T) {
	args, err := buildArgs("bot@exemple.com", []string{"-C/etc/evil.cf"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if args[2] != "--" || args[3] != "-C/etc/evil.cf" {
		t.Fatalf("flag-like recipient not guarded by --: %v", args)
	}
}

func TestBuildArgsRejectsControlBytes(t *testing.T) {
	cases := []struct {
		name string
		from string
		to   []string
	}{
		{"CRLF in recipient", "bot@exemple.com", []string{"jean@exemple.com\r\nBcc: victim@elsewhere.com"}},
		{"newline in recipient", "bot@exemple.com", []string{"jean@exemple.com\ninjected"}},
		{"NUL in sender", "bot@exemple.com\x00", []string{"jean@exemple.com"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := buildArgs(tc.from, tc.to); err == nil {
				t.Fatalf("buildArgs(%q, %q) = nil error, want rejection", tc.from, tc.to)
			}
		})
	}
}

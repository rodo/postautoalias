package mailmsg

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/rodo/postautoalias/internal/core"
)

func TestParse(t *testing.T) {
	raw := "From: Jean Dupont <jean.dupont@exemple.com>\r\n" +
		"Subject: test\r\n" +
		"\r\n" +
		"corps du message\r\n"
	in, err := Parse(strings.NewReader(raw))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if in.From != "jean.dupont@exemple.com" {
		t.Errorf("From = %q, want jean.dupont@exemple.com", in.From)
	}
	if in.Subject != "test" {
		t.Errorf("Subject = %q, want test", in.Subject)
	}
}

func TestParseFromClamped(t *testing.T) {
	// A malformed, oversized From header must be retained for auditing but
	// bounded, so it cannot grow audit_log.from_header without limit (CWE-770).
	huge := strings.Repeat("a", 5000) // no "@", so mail.ParseAddress fails
	raw := "From: " + huge + "\r\n" +
		"Subject: test\r\n" +
		"\r\n" +
		"corps\r\n"
	in, err := Parse(strings.NewReader(raw))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if got := utf8.RuneCountInString(in.From); got != maxFromLen {
		t.Errorf("len(From) = %d, want %d", got, maxFromLen)
	}
}

func TestClampRuneBoundary(t *testing.T) {
	// Truncation must land on a rune boundary so the result stays valid UTF-8.
	s := strings.Repeat("é", 400) // 2 bytes per rune, 400 runes
	got := clamp(s, maxFromLen)
	if utf8.RuneCountInString(got) != maxFromLen {
		t.Errorf("rune count = %d, want %d", utf8.RuneCountInString(got), maxFromLen)
	}
	if !utf8.ValidString(got) {
		t.Errorf("clamp produced invalid UTF-8: %q", got)
	}
	if short := clamp("hello", maxFromLen); short != "hello" {
		t.Errorf("clamp shortened a value under the cap: %q", short)
	}
}

func TestDomainOf(t *testing.T) {
	cases := map[string]string{
		"jean@Exemple.com": "exemple.com",
		"a@b@exemple.com":  "exemple.com",
		"no-at":            "",
		"trailing@":        "",
		"":                 "",
	}
	for addr, want := range cases {
		if got := DomainOf(addr); got != want {
			t.Errorf("DomainOf(%q) = %q, want %q", addr, got, want)
		}
	}
}

func TestParseCommand(t *testing.T) {
	cases := []struct {
		subject  string
		wantKind CmdKind
		wantArg  string
	}{
		{"new", CmdNew, ""},
		{"  new  ", CmdNew, ""},
		{"NEW", CmdNew, ""},
		{"New", CmdNew, ""},
		{"new alias", CmdHelp, ""}, // extra token -> help
		{"destroy a@exemple.com", CmdDestroy, "a@exemple.com"},
		{"DESTROY a@exemple.com", CmdDestroy, "a@exemple.com"},
		{"destroy", CmdHelp, ""},     // missing argument -> help
		{"destroy a b", CmdHelp, ""}, // too many tokens -> help
		{"list", CmdList, ""},
		{"  LIST ", CmdList, ""},
		{"list all", CmdHelp, ""},    // too many tokens -> help
		{"", CmdHelp, ""},            // empty -> help
		{"   ", CmdHelp, ""},         // whitespace -> help
		{"help", CmdHelp, ""},        // unknown -> help
		{"foo bar baz", CmdHelp, ""}, // unknown -> help
	}
	for _, tc := range cases {
		t.Run(tc.subject, func(t *testing.T) {
			got := ParseCommand(tc.subject)
			if got.Kind != tc.wantKind || got.Arg != tc.wantArg {
				t.Errorf("ParseCommand(%q) = {%v, %q}, want {%v, %q}",
					tc.subject, got.Kind, got.Arg, tc.wantKind, tc.wantArg)
			}
		})
	}
}

func TestBuildHelpAndError(t *testing.T) {
	help := string(BuildHelp("bot@exemple.com", "jean@exemple.com"))
	for _, want := range []string{"Subject: Commandes disponibles", "new", "destroy <alias>", "list"} {
		if !strings.Contains(help, want) {
			t.Errorf("help missing %q:\n%s", want, help)
		}
	}

	errMsg := string(BuildError("bot@exemple.com", "jean@exemple.com", "alias introuvable : x@exemple.com"))
	if !strings.Contains(errMsg, "alias introuvable : x@exemple.com") {
		t.Errorf("error missing reason:\n%s", errMsg)
	}

	destroy := string(BuildDestroyConfirmation("bot@exemple.com", "jean@exemple.com", "a1b2c3d4@exemple.com"))
	if !strings.Contains(destroy, "Subject: Alias désactivé : a1b2c3d4@exemple.com") {
		t.Errorf("destroy confirmation subject wrong:\n%s", destroy)
	}
}

func TestBuildConfirmation(t *testing.T) {
	msg := string(BuildConfirmation(
		"bot@exemple.com", "jean@exemple.com",
		"Votre nouvel alias : {alias}",
		"a1b2c3d4@exemple.com", "jean@exemple.com"))

	if !strings.Contains(msg, "Subject: Votre nouvel alias : a1b2c3d4@exemple.com") {
		t.Errorf("subject not templated:\n%s", msg)
	}
	if !strings.Contains(msg, "To: jean@exemple.com") {
		t.Errorf("missing To header:\n%s", msg)
	}
	if !strings.Contains(msg, "a1b2c3d4@exemple.com") {
		t.Errorf("body missing alias:\n%s", msg)
	}
	if !strings.Contains(msg, "\r\n\r\n") {
		t.Errorf("missing header/body separator:\n%s", msg)
	}
}

func TestParseFromInvalidUTF8(t *testing.T) {
	// Raw header bytes that are not UTF-8 must be replaced, otherwise the
	// audit INSERT fails on a UTF-8 database and the record is lost (CWE-176).
	raw := "From: bad\xff\xfeheader\r\n" +
		"Subject: new\r\n" +
		"\r\n"
	in, err := Parse(strings.NewReader(raw))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if !utf8.ValidString(in.From) {
		t.Errorf("From is not valid UTF-8: %q", in.From)
	}
	if !strings.HasPrefix(in.From, "bad") || !strings.HasSuffix(in.From, "header") {
		t.Errorf("From = %q, want the valid parts kept", in.From)
	}
}

func TestSanitize(t *testing.T) {
	if got := Sanitize("ok@exemple.com", MaxAddrLen); got != "ok@exemple.com" {
		t.Errorf("Sanitize changed a clean value: %q", got)
	}
	got := Sanitize(strings.Repeat("a\xff", 1000), 10)
	if !utf8.ValidString(got) || utf8.RuneCountInString(got) != 10 {
		t.Errorf("Sanitize = %q, want 10 valid runes", got)
	}
}

func TestBuildList(t *testing.T) {
	at := time.Date(2026, 12, 24, 9, 30, 0, 0, time.UTC)
	aliases := []core.AliasInfo{
		{Alias: "jean-pomme-12@exemple.com", CreatedAt: at, Active: true},
		{Alias: "a1b2c3d4@exemple.com", CreatedAt: at.Add(-24 * time.Hour), Active: false},
	}

	msg := string(BuildList("bot@exemple.com", "jean@exemple.com", aliases, 2))
	for _, want := range []string{
		"Subject: Vos alias (2)",
		"Vous avez 2 alias :",
		"2026-12-24 09:30 UTC    actif     jean-pomme-12@exemple.com",
		"2026-12-23 09:30 UTC    inactif   a1b2c3d4@exemple.com",
	} {
		if !strings.Contains(msg, want) {
			t.Errorf("list missing %q:\n%s", want, msg)
		}
	}

	truncated := string(BuildList("bot@exemple.com", "jean@exemple.com", aliases[:1], 7))
	if !strings.Contains(truncated, "Subject: Vos alias (7)") ||
		!strings.Contains(truncated, "Vous avez 7 alias ; voici les 1 plus récents") {
		t.Errorf("truncation not reported:\n%s", truncated)
	}

	empty := string(BuildList("bot@exemple.com", "jean@exemple.com", nil, 0))
	if !strings.Contains(empty, "Subject: Vos alias (0)") || !strings.Contains(empty, "aucun alias") {
		t.Errorf("empty list wrong:\n%s", empty)
	}
}

package mailmsg

import (
	"strings"
	"testing"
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
	for _, want := range []string{"Subject: Commandes disponibles", "new", "destroy <alias>"} {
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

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

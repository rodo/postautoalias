package mailmsg

import (
	"bytes"
	"strings"
	"testing"
	"unicode/utf8"
)

// Native Go fuzz targets for the functions that read attacker-controlled input
// (raw message, Subject, From, SASL identity). In a plain `go test` run only the
// seed corpus (f.Add + testdata/fuzz/) is replayed; the release workflow runs
// each target with -fuzz for a bounded time. Run one locally with:
//
//	go test ./internal/mailmsg/ -run='^$' -fuzz='^FuzzParse$' -fuzztime=1m
//
// A failing input is written to testdata/fuzz/<Target>/: commit it, it becomes
// a regression test.

// Parse must never panic on a raw message, and the From it keeps must stay
// storable in audit_log: valid UTF-8 (CWE-176) and bounded (CWE-770).
func FuzzParse(f *testing.F) {
	f.Add([]byte("From: jean@exemple.com\r\nSubject: new\r\n\r\ncorps\r\n"))
	f.Add([]byte("From: \"Jean\" <jean@exemple.com>\r\nSubject: destroy a1b2c3d4@exemple.com\r\n\r\n"))
	f.Add([]byte("From: pas une adresse \xff\xfe\r\nSubject: =?UTF-8?B?bmV3?=\r\n\r\n"))
	f.Add([]byte("Subject: sans from\r\n\r\n"))
	f.Add([]byte("From: " + strings.Repeat("x", 1000) + "\r\n\r\n"))
	f.Fuzz(func(t *testing.T, raw []byte) {
		in, err := Parse(bytes.NewReader(raw))
		if err != nil {
			return // a malformed message may be refused, never crash
		}
		if !utf8.ValidString(in.From) {
			t.Errorf("From is not valid UTF-8: %q", in.From)
		}
		if n := utf8.RuneCountInString(in.From); n > maxFromLen {
			t.Errorf("From has %d runes, want <= %d", n, maxFromLen)
		}
	})
}

// Sanitize always returns bounded, valid UTF-8, and is idempotent.
func FuzzSanitize(f *testing.F) {
	f.Add("jean@exemple.com", MaxAddrLen)
	f.Add("\xff\xfe abc", 2)
	f.Add("ééé", 1)
	f.Add("", 0)
	f.Fuzz(func(t *testing.T, s string, maxRunes int) {
		if maxRunes < 0 || maxRunes > 4096 {
			return // keep to the range the code actually uses
		}
		got := Sanitize(s, maxRunes)
		if !utf8.ValidString(got) {
			t.Fatalf("Sanitize(%q, %d) = %q, not valid UTF-8", s, maxRunes, got)
		}
		if n := utf8.RuneCountInString(got); n > maxRunes {
			t.Fatalf("Sanitize(%q, %d) has %d runes", s, maxRunes, n)
		}
		if again := Sanitize(got, maxRunes); again != got {
			t.Fatalf("not idempotent: %q -> %q", got, again)
		}
	})
}

// ParseCommand is strict: help/new/list never carry an argument, destroy carries
// exactly one whitespace-free token.
func FuzzParseCommand(f *testing.F) {
	for _, s := range []string{"", "new", "NEW", " new ", "new x", "destroy", "destroy a@b.c", "Destroy a@b.c extra", " new"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, subject string) {
		c := ParseCommand(subject)
		switch c.Kind {
		case CmdHelp, CmdNew, CmdList:
			if c.Arg != "" {
				t.Fatalf("ParseCommand(%q): unexpected arg %q for kind %v", subject, c.Arg, c.Kind)
			}
		case CmdDestroy:
			if c.Arg == "" || len(strings.Fields(c.Arg)) != 1 || c.Arg != strings.TrimSpace(c.Arg) {
				t.Fatalf("ParseCommand(%q): invalid destroy arg %q", subject, c.Arg)
			}
		default:
			t.Fatalf("ParseCommand(%q): unknown kind %v", subject, c.Kind)
		}
	})
}

// DomainOf returns "" or a lower-cased domain without '@' that is a suffix of
// the input (modulo case). Its result gates cross-domain requests (CWE-863).
func FuzzDomainOf(f *testing.F) {
	for _, s := range []string{"jean@exemple.com", "Jean@Exemple.COM", "jean", "jean@", "@", "a@b@c.fr", ""} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, addr string) {
		d := DomainOf(addr)
		if d == "" {
			return
		}
		if strings.Contains(d, "@") {
			t.Fatalf("DomainOf(%q) = %q contains '@'", addr, d)
		}
		if d != strings.ToLower(d) {
			t.Fatalf("DomainOf(%q) = %q is not lower-cased", addr, d)
		}
		if !strings.HasSuffix(strings.ToLower(addr), "@"+d) {
			t.Fatalf("DomainOf(%q) = %q is not the part after the last '@'", addr, d)
		}
	})
}

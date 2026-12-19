// Package mailmsg parses the incoming trigger message and builds the
// confirmation message, using only the standard library.
package mailmsg

import (
	"bytes"
	"fmt"
	"io"
	"net/mail"
	"strings"
	"unicode/utf8"
)

// maxFromLen caps, in characters, the From value we retain. A valid address is
// at most 254 octets (RFC 5321 §4.5.3.1); anything longer is malformed and kept
// only for auditing. Bounding it here stops an attacker reaching the trigger
// address from writing arbitrarily large From headers to audit_log.from_header
// and growing storage without limit (CWE-770). Kept in sync with the CHECK in
// migrations/0002_bound_from_header.sql.
const maxFromLen = 256

// Incoming holds the few fields we care about from the trigger message.
// The authenticated SASL identity — not these headers — is the source of truth
// for authorization and the alias destination; From is kept only for auditing.
type Incoming struct {
	From    string
	Subject string
}

// Parse reads an RFC 5322 message and extracts the From address and Subject.
func Parse(r io.Reader) (*Incoming, error) {
	msg, err := mail.ReadMessage(r)
	if err != nil {
		return nil, fmt.Errorf("mailmsg: parse: %w", err)
	}
	in := &Incoming{Subject: msg.Header.Get("Subject")}
	if f := msg.Header.Get("From"); f != "" {
		if addr, err := mail.ParseAddress(f); err == nil {
			in.From = addr.Address
		} else {
			in.From = strings.TrimSpace(f)
		}
		in.From = Sanitize(in.From, maxFromLen)
	}
	return in, nil
}

// MaxAddrLen is the longest valid email address, in octets (RFC 5321
// §4.5.3.1 path limit minus the angle brackets).
const MaxAddrLen = 254

// Sanitize makes an attacker-controlled header value safe to store: invalid
// UTF-8 sequences are replaced by U+FFFD, then the result is truncated to
// maxRunes runes. Raw mail headers may carry arbitrary bytes, and a non-UTF-8
// value would make the audit INSERT fail on a UTF-8 database, silently losing
// the audit record of an otherwise successful operation (CWE-176, CWE-778).
func Sanitize(s string, maxRunes int) string {
	return clamp(strings.ToValidUTF8(s, "\uFFFD"), maxRunes)
}

// clamp truncates s to at most maxRunes runes, on a rune boundary so the result
// is always valid UTF-8 (a half-encoded rune would make the audit INSERT fail
// on a UTF-8 database).
func clamp(s string, maxRunes int) string {
	if utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	n := 0
	for i := range s {
		if n == maxRunes {
			return s[:i]
		}
		n++
	}
	return s
}

// CmdKind is the command carried in the trigger message subject.
type CmdKind int

const (
	CmdHelp    CmdKind = iota // unknown, absent or malformed -> send help
	CmdNew                    // create a new alias
	CmdDestroy                // deactivate one of the sender's aliases
)

// Command is the parsed subject command.
type Command struct {
	Kind CmdKind
	Arg  string // for CmdDestroy: the alias address to deactivate
}

// ParseCommand reads the (trimmed) subject with strict matching:
//
//	"new"               -> CmdNew            (exactly one token)
//	"destroy <alias>"   -> CmdDestroy        (exactly two tokens)
//	anything else/empty -> CmdHelp
//
// The command keyword is case-insensitive; the structure is strict.
func ParseCommand(subject string) Command {
	fields := strings.Fields(subject)
	if len(fields) == 0 {
		return Command{Kind: CmdHelp}
	}
	switch strings.ToLower(fields[0]) {
	case "new":
		if len(fields) == 1 {
			return Command{Kind: CmdNew}
		}
	case "destroy":
		if len(fields) == 2 {
			return Command{Kind: CmdDestroy, Arg: fields[1]}
		}
	}
	return Command{Kind: CmdHelp}
}

// DomainOf returns the lower-cased domain part of an email address, or "".
func DomainOf(addr string) string {
	at := strings.LastIndex(addr, "@")
	if at < 0 || at == len(addr)-1 {
		return ""
	}
	return strings.ToLower(addr[at+1:])
}

// BuildConfirmation returns a ready-to-send plain-text confirmation message.
// {alias} in subjectTmpl is replaced by the created alias.
func BuildConfirmation(botFrom, to, subjectTmpl, alias, destination string) []byte {
	subject := strings.ReplaceAll(subjectTmpl, "{alias}", alias)
	body := "Bonjour,\r\n\r\n" +
		"Un nouvel alias vient d'être créé à votre demande :\r\n\r\n" +
		fmt.Sprintf("    %s  →  %s\r\n\r\n", alias, destination) +
		"Tout message envoyé à cet alias vous sera transféré.\r\n\r\n" +
		"— postautoalias\r\n"
	return message(botFrom, to, subject, body)
}

// BuildDestroyConfirmation acknowledges a successful 'destroy'.
func BuildDestroyConfirmation(botFrom, to, alias string) []byte {
	body := "Bonjour,\r\n\r\n" +
		fmt.Sprintf("L'alias suivant a été désactivé à votre demande :\r\n\r\n    %s\r\n\r\n", alias) +
		"Les messages qui lui sont adressés ne seront plus transférés.\r\n\r\n" +
		"— postautoalias\r\n"
	return message(botFrom, to, "Alias désactivé : "+alias, body)
}

// BuildError reports an explicit, human-readable failure (e.g. a 'destroy' that
// could not be applied). Only sent to authenticated, authorized senders.
func BuildError(botFrom, to, reason string) []byte {
	body := "Bonjour,\r\n\r\n" +
		"Votre demande n'a pas pu être traitée :\r\n\r\n" +
		fmt.Sprintf("    %s\r\n\r\n", reason) +
		"Répondez avec un sujet vide pour recevoir l'aide des commandes.\r\n\r\n" +
		"— postautoalias\r\n"
	return message(botFrom, to, "Votre demande n'a pas pu être traitée", body)
}

// BuildHelp explains the available commands.
func BuildHelp(botFrom, to string) []byte {
	body := "Bonjour,\r\n\r\n" +
		"Indiquez la commande dans le SUJET du message :\r\n\r\n" +
		"    new                        crée un nouvel alias qui vous est redirigé\r\n" +
		"    destroy <alias>            désactive un de vos alias\r\n" +
		"                               ex. destroy a1b2c3d4@exemple.com\r\n\r\n" +
		"Toute autre commande affiche ce message.\r\n\r\n" +
		"— postautoalias\r\n"
	return message(botFrom, to, "Commandes disponibles", body)
}

// message assembles a plain-text UTF-8 message with the given headers and body.
func message(botFrom, to, subject, body string) []byte {
	var b bytes.Buffer
	fmt.Fprintf(&b, "From: %s\r\n", botFrom)
	fmt.Fprintf(&b, "To: %s\r\n", to)
	fmt.Fprintf(&b, "Subject: %s\r\n", subject)
	fmt.Fprint(&b, "MIME-Version: 1.0\r\n")
	fmt.Fprint(&b, "Content-Type: text/plain; charset=UTF-8\r\n")
	fmt.Fprint(&b, "\r\n")
	b.WriteString(body)
	return b.Bytes()
}

// Package mailmsg parses the incoming trigger message and builds the
// confirmation message, using only the standard library.
package mailmsg

import (
	"bytes"
	"fmt"
	"io"
	"net/mail"
	"strings"
)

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
	}
	return in, nil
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
	var b bytes.Buffer
	fmt.Fprintf(&b, "From: %s\r\n", botFrom)
	fmt.Fprintf(&b, "To: %s\r\n", to)
	fmt.Fprintf(&b, "Subject: %s\r\n", subject)
	fmt.Fprint(&b, "MIME-Version: 1.0\r\n")
	fmt.Fprint(&b, "Content-Type: text/plain; charset=UTF-8\r\n")
	fmt.Fprint(&b, "\r\n")
	fmt.Fprint(&b, "Bonjour,\r\n\r\n")
	fmt.Fprint(&b, "Un nouvel alias vient d'être créé à votre demande :\r\n\r\n")
	fmt.Fprintf(&b, "    %s  →  %s\r\n\r\n", alias, destination)
	fmt.Fprint(&b, "Tout message envoyé à cet alias vous sera transféré.\r\n\r\n")
	fmt.Fprint(&b, "— postautoalias\r\n")
	return b.Bytes()
}

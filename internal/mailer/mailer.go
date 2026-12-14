// Package mailer sends the confirmation message through the local sendmail
// binary, keeping delivery inside the Postfix flow (no extra dependency).
package mailer

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"

	"github.com/rodo/postautoalias/internal/core"
)

// Sendmail sends messages by piping them to the sendmail command.
type Sendmail struct {
	Path string
}

// NewSendmail returns a Sendmail using the conventional path.
func NewSendmail() *Sendmail {
	return &Sendmail{Path: "/usr/sbin/sendmail"}
}

// Send delivers msg from the given envelope sender to the recipients.
func (s *Sendmail) Send(ctx context.Context, from string, to []string, msg []byte) error {
	args, err := buildArgs(from, to)
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, s.Path, args...)
	cmd.Stdin = bytes.NewReader(msg)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("mailer: sendmail: %w: %s", err, bytes.TrimSpace(out))
	}
	return nil
}

// buildArgs assembles the sendmail argument vector, rejecting any address that
// carries a control byte. The envelope addresses become process arguments, so a
// control byte could smuggle data; callers already validate the identity, this
// keeps the mailer self-protecting. The "--" terminator ends option parsing so
// a recipient beginning with '-' can never be read as a sendmail flag
// (argument injection, CWE-88).
func buildArgs(from string, to []string) ([]string, error) {
	if core.ContainsControl(from) {
		return nil, fmt.Errorf("mailer: invalid envelope sender")
	}
	for _, r := range to {
		if core.ContainsControl(r) {
			return nil, fmt.Errorf("mailer: invalid recipient")
		}
	}
	return append([]string{"-f", from, "--"}, to...), nil
}

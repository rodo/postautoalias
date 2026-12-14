// Package mailer sends the confirmation message through the local sendmail
// binary, keeping delivery inside the Postfix flow (no extra dependency).
package mailer

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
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
	args := append([]string{"-f", from}, to...)
	cmd := exec.CommandContext(ctx, s.Path, args...)
	cmd.Stdin = bytes.NewReader(msg)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("mailer: sendmail: %w: %s", err, bytes.TrimSpace(out))
	}
	return nil
}

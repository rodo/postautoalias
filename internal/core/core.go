// Package core holds shared types and sentinel errors used across packages.
// It has no external dependencies so both the storage layer and the handler
// can import it without pulling in the database driver.
package core

import (
	"errors"
	"time"
)

// Outcome is the result recorded in the audit log for a creation attempt.
type Outcome string

const (
	OutcomeCreated              Outcome = "created"
	OutcomeDestroyed            Outcome = "destroyed"
	OutcomeDestroyFailed        Outcome = "destroy_failed"
	OutcomeHelp                 Outcome = "help"
	OutcomeListed               Outcome = "listed"
	OutcomeRejectedUnauthorized Outcome = "rejected_unauthorized"
	OutcomeRejectedUnauth       Outcome = "rejected_unauthenticated"
	OutcomeRateLimited          Outcome = "rate_limited"
	OutcomeError                Outcome = "error"
)

// DeactivateStatus is the result of a 'destroy' command at the storage layer.
type DeactivateStatus int

const (
	DeactivateDone            DeactivateStatus = iota // alias was active and is now inactive
	DeactivateNotFound                                // no such alias
	DeactivateNotOwned                                // alias exists but belongs to someone else
	DeactivateAlreadyInactive                         // alias exists, owned, but already inactive
)

// AliasInfo describes one alias as reported by the 'list' command.
type AliasInfo struct {
	Alias     string
	CreatedAt time.Time
	Active    bool
}

// AuditEntry is one row to append to the audit_log table.
type AuditEntry struct {
	SASLUser   string
	FromHeader string
	Outcome    Outcome
	Alias      string
	Detail     string
}

var (
	// ErrRateLimited is returned when a per-sender or global limit is reached.
	ErrRateLimited = errors.New("rate limit exceeded")
	// ErrExhausted is returned when alias generation kept colliding.
	ErrExhausted = errors.New("alias generation attempts exhausted")
)

// ContainsControl reports whether s holds an ASCII control byte (0x00–0x1F or
// 0x7F), which includes CR and LF. Such a byte in the trusted SASL identity
// would allow mail-header injection when the identity is written into a To:
// header (CWE-93), or argument smuggling into the sendmail command (CWE-88).
// A well-formed address never contains one. The scan is byte-wise on purpose:
// every byte of a valid multi-byte UTF-8 rune is >= 0x80, so no control byte
// can hide inside one.
func ContainsControl(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] == 0x7f {
			return true
		}
	}
	return false
}

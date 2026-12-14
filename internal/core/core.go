// Package core holds shared types and sentinel errors used across packages.
// It has no external dependencies so both the storage layer and the handler
// can import it without pulling in the database driver.
package core

import "errors"

// Outcome is the result recorded in the audit log for a creation attempt.
type Outcome string

const (
	OutcomeCreated              Outcome = "created"
	OutcomeRejectedUnauthorized Outcome = "rejected_unauthorized"
	OutcomeRejectedUnauth       Outcome = "rejected_unauthenticated"
	OutcomeRateLimited          Outcome = "rate_limited"
	OutcomeError                Outcome = "error"
)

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

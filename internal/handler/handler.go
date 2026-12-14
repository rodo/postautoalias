// Package handler orchestrates one alias-creation request. It depends only on
// interfaces (Store, Mailer), so it is fully unit-testable without a database
// or a mail server.
package handler

import (
	"bytes"
	"context"
	"errors"
	"strings"

	"github.com/rquiedeville/postautoalias/internal/config"
	"github.com/rquiedeville/postautoalias/internal/core"
	"github.com/rquiedeville/postautoalias/internal/exitcode"
	"github.com/rquiedeville/postautoalias/internal/mailmsg"
)

// Store is the persistence contract the handler needs.
type Store interface {
	IsAllowed(ctx context.Context, user string) (bool, error)
	// CreateAlias atomically enforces the rate limits and inserts a new alias,
	// returning the full created alias. It returns core.ErrRateLimited or
	// core.ErrExhausted for those specific cases.
	CreateAlias(ctx context.Context, createdBy, destination, domain string) (string, error)
	LogAudit(ctx context.Context, e core.AuditEntry) error
}

// Mailer sends the confirmation message.
type Mailer interface {
	Send(ctx context.Context, from string, to []string, msg []byte) error
}

// Input is the data extracted from the Postfix pipe invocation.
type Input struct {
	SASLUser string // authenticated identity (source of truth)
	Domain   string // alias domain (recipient domain)
	Raw      []byte // raw trigger message, read from stdin
}

// Handler ties the configuration, store and mailer together.
type Handler struct {
	cfg    *config.Config
	store  Store
	mailer Mailer
}

// New builds a Handler.
func New(cfg *config.Config, store Store, mailer Mailer) *Handler {
	return &Handler{cfg: cfg, store: store, mailer: mailer}
}

// Handle processes one request and returns a sysexits.h exit code.
func (h *Handler) Handle(ctx context.Context, in Input) int {
	fromHeader := ""
	if len(in.Raw) > 0 {
		if msg, err := mailmsg.Parse(bytes.NewReader(in.Raw)); err == nil {
			fromHeader = msg.From
		}
	}

	user := strings.ToLower(strings.TrimSpace(in.SASLUser))

	// 1. Must be authenticated.
	if user == "" {
		h.audit(ctx, core.AuditEntry{FromHeader: fromHeader, Outcome: core.OutcomeRejectedUnauth, Detail: "no SASL identity"})
		return exitcode.NoPerm
	}

	// 2. Domain must be served by this instance.
	domain := strings.ToLower(strings.TrimSpace(in.Domain))
	if domain == "" {
		domain = mailmsg.DomainOf(user)
	}
	if !h.cfg.ManagesDomain(domain) {
		h.audit(ctx, core.AuditEntry{SASLUser: user, FromHeader: fromHeader, Outcome: core.OutcomeError, Detail: "unmanaged domain: " + domain})
		return exitcode.NoPerm
	}

	// 3. Sender must be allowed to create aliases.
	allowed, err := h.store.IsAllowed(ctx, user)
	if err != nil {
		h.audit(ctx, core.AuditEntry{SASLUser: user, FromHeader: fromHeader, Outcome: core.OutcomeError, Detail: "is-allowed: " + err.Error()})
		return exitcode.TempFail
	}
	if !allowed {
		h.audit(ctx, core.AuditEntry{SASLUser: user, FromHeader: fromHeader, Outcome: core.OutcomeRejectedUnauthorized})
		return exitcode.NoPerm
	}

	// 4. Create the alias (quota-guarded, atomic in the store). The alias
	//    redirects to the authenticated identity, never to a spoofable header.
	alias, err := h.store.CreateAlias(ctx, user, user, domain)
	switch {
	case errors.Is(err, core.ErrRateLimited):
		// Permanent reject: do NOT ask Postfix to retry (avoids a retry storm).
		h.audit(ctx, core.AuditEntry{SASLUser: user, FromHeader: fromHeader, Outcome: core.OutcomeRateLimited, Detail: err.Error()})
		return exitcode.NoPerm
	case errors.Is(err, core.ErrExhausted):
		h.audit(ctx, core.AuditEntry{SASLUser: user, FromHeader: fromHeader, Outcome: core.OutcomeError, Detail: err.Error()})
		return exitcode.TempFail
	case err != nil:
		h.audit(ctx, core.AuditEntry{SASLUser: user, FromHeader: fromHeader, Outcome: core.OutcomeError, Detail: err.Error()})
		return exitcode.TempFail
	}

	// 5. Send the confirmation. The alias already exists, so a send failure is
	//    logged but not fatal.
	msg := mailmsg.BuildConfirmation(h.cfg.Mail.BotFrom, user, h.cfg.Mail.ConfirmationSubject, alias, user)
	if err := h.mailer.Send(ctx, h.cfg.Mail.BotFrom, []string{user}, msg); err != nil {
		h.audit(ctx, core.AuditEntry{SASLUser: user, FromHeader: fromHeader, Outcome: core.OutcomeCreated, Alias: alias, Detail: "confirmation send failed: " + err.Error()})
		return exitcode.OK
	}

	h.audit(ctx, core.AuditEntry{SASLUser: user, FromHeader: fromHeader, Outcome: core.OutcomeCreated, Alias: alias})
	return exitcode.OK
}

// audit records an attempt on a best-effort basis.
func (h *Handler) audit(ctx context.Context, e core.AuditEntry) {
	_ = h.store.LogAudit(ctx, e)
}

// Package handler orchestrates one alias-creation request. It depends only on
// interfaces (Store, Mailer), so it is fully unit-testable without a database
// or a mail server.
package handler

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/rodo/postautoalias/internal/config"
	"github.com/rodo/postautoalias/internal/core"
	"github.com/rodo/postautoalias/internal/exitcode"
	"github.com/rodo/postautoalias/internal/mailmsg"
	"github.com/rodo/postautoalias/internal/trace"
)

// Store is the persistence contract the handler needs.
type Store interface {
	IsAllowed(ctx context.Context, user string) (bool, error)
	// CreateAlias atomically enforces the rate limits and inserts a new alias,
	// returning the full created alias. It returns core.ErrRateLimited or
	// core.ErrExhausted for those specific cases.
	CreateAlias(ctx context.Context, createdBy, destination, domain string) (string, error)
	// DeactivateAlias sets active = FALSE for an alias owned by owner, reporting
	// the outcome via core.DeactivateStatus.
	DeactivateAlias(ctx context.Context, alias, owner string) (core.DeactivateStatus, error)
	// ListAliases returns at most limit aliases created by owner, newest
	// first, and the total number of aliases owner has.
	ListAliases(ctx context.Context, owner string, limit int) ([]core.AliasInfo, int, error)
	LogAudit(ctx context.Context, e core.AuditEntry) error
}

// Mailer sends the confirmation message.
type Mailer interface {
	Send(ctx context.Context, from string, to []string, msg []byte) error
}

// Input is the data extracted from the Postfix pipe invocation.
type Input struct {
	SASLUser   string // authenticated identity (source of truth)
	Domain     string // alias domain (recipient domain)
	ClientAddr string // remote client IP (${client_address}), for the mail log
	Raw        []byte // raw trigger message, read from stdin
}

// Handler ties the configuration, store and mailer together.
type Handler struct {
	cfg    *config.Config
	store  Store
	mailer Mailer
	logw   io.Writer // operational log sink; os.Stderr until SetLogWriter
	trace  trace.Func
}

// New builds a Handler. Operational log lines go to os.Stderr by default;
// production injects a syslog writer with SetLogWriter so rejections land in
// the mail log (where fail2ban can see them).
func New(cfg *config.Config, store Store, mailer Mailer) *Handler {
	return &Handler{cfg: cfg, store: store, mailer: mailer, logw: os.Stderr}
}

// SetLogWriter redirects operational log lines to w (e.g. a *syslog.Writer).
func (h *Handler) SetLogWriter(w io.Writer) { h.logw = w }

// SetTrace enables step-by-step debug output (--verbose).
func (h *Handler) SetTrace(t trace.Func) { h.trace = t }

// Handle processes one request and returns a sysexits.h exit code. No mail is
// ever sent to an unauthenticated or unauthorized sender; help, error and
// confirmation mails only go to authenticated, authorized senders.
func (h *Handler) Handle(ctx context.Context, in Input) int {
	fromHeader, subject := "", ""
	if len(in.Raw) > 0 {
		if msg, err := mailmsg.Parse(bytes.NewReader(in.Raw)); err == nil {
			fromHeader, subject = msg.From, msg.Subject
			h.trace.Printf("message: parsed, From=%q Subject=%q", fromHeader, subject)
		} else {
			h.trace.Printf("message: cannot parse (%v), treated as empty", err)
		}
	} else {
		h.trace.Printf("message: empty")
	}

	user := strings.ToLower(strings.TrimSpace(in.SASLUser))

	// client is logged on the rejection paths so fail2ban can ban the source.
	// Postfix fills ${client_address}; it is empty for locally-injected mail.
	client := strings.TrimSpace(in.ClientAddr)
	if client == "" {
		client = "-"
	}

	// 1. Must be authenticated.
	//
	// Exit OK (silent discard), NOT NoPerm: this is the only branch reachable by
	// an unauthenticated client, whose envelope sender may be forged. Postfix has
	// already queued the message by the time the pipe runs, so a non-zero exit
	// would make it emit a bounce to that forged address — backscatter (CWE-406).
	// Discarding silently keeps the bot from ever amplifying mail to third parties.
	// Postfix should also reject the trigger at RCPT for unauthenticated clients
	// (see docs/INSTALLATION.md §7.5); this is the in-process backstop.
	h.trace.Printf("identity: sasl_username=%q client=%s", user, client)
	if user == "" {
		h.trace.Printf("auth: REJECT no SASL identity (unauthenticated) -> silent discard")
		// Silent to the sender (no bounce), but logged locally: the mail log is
		// where operators see unauthenticated clients hitting the trigger. The
		// envelope/From is forgeable, so %q escapes it against log injection.
		h.logf("rejected unauthenticated sender: client=%s from=%q", client, fromHeader)
		h.audit(ctx, core.AuditEntry{FromHeader: fromHeader, Outcome: core.OutcomeRejectedUnauth, Detail: "no SASL identity"})
		return exitcode.OK
	}

	// 1b. The identity must be free of control bytes. It is written verbatim
	// into the To: header and passed as a sendmail recipient, so a CR/LF would
	// enable mail-header injection (CWE-93) and a control byte argument
	// smuggling (CWE-88). A real SASL identity never carries one. Silent discard
	// (no bounce) like the unauthenticated path, but logged for operators; %q
	// escapes the control bytes so the log line itself is not injectable.
	if core.ContainsControl(user) {
		h.trace.Printf("auth: REJECT control byte in SASL identity -> silent discard")
		h.logf("rejected malformed sender identity: client=%s sasl=%q", client, user)
		h.audit(ctx, core.AuditEntry{FromHeader: fromHeader, Outcome: core.OutcomeError, Detail: "control byte in SASL identity"})
		return exitcode.OK
	}

	// 2. Domain must be served by this instance.
	domain := strings.ToLower(strings.TrimSpace(in.Domain))
	if domain == "" {
		domain = mailmsg.DomainOf(user)
		h.trace.Printf("domain: empty argument, taken from SASL identity: %q", domain)
	}
	if !h.cfg.ManagesDomain(domain) {
		h.trace.Printf("domain: REJECT %q is not in managed_domains %q", domain, h.cfg.ManagedDomains)
		h.audit(ctx, core.AuditEntry{SASLUser: user, FromHeader: fromHeader, Outcome: core.OutcomeError, Detail: "unmanaged domain: " + domain})
		return exitcode.NoPerm
	}
	h.trace.Printf("domain: %q is managed", domain)

	// 2b. The alias domain must be the SASL identity's own domain. managed_domains
	// is instance-wide, so without this check an allowed user of one domain could
	// write to another managed domain's trigger and mint aliases there that
	// forward to their own mailbox (CWE-863). An identity without a domain part
	// is refused too: it cannot be an alias destination anyway. Logged to the
	// mail log, like an unauthorized sender, so operators see the attempt.
	if userDomain := mailmsg.DomainOf(user); domain != userDomain {
		h.trace.Printf("domain: REJECT %q is not the SASL identity's domain %q", domain, userDomain)
		h.logf("rejected cross-domain request: client=%s sasl=%q domain=%q", client, user, domain)
		h.audit(ctx, core.AuditEntry{SASLUser: user, FromHeader: fromHeader, Outcome: core.OutcomeError, Detail: "cross-domain request: " + domain})
		return exitcode.NoPerm
	}

	// 3. Sender must be authorized. Below this point, replies are allowed.
	allowed, err := h.store.IsAllowed(ctx, user)
	if err != nil {
		h.trace.Printf("auth: allowed_senders lookup failed: %v", err)
		h.audit(ctx, core.AuditEntry{SASLUser: user, FromHeader: fromHeader, Outcome: core.OutcomeError, Detail: "is-allowed: " + err.Error()})
		return exitcode.TempFail
	}
	if !allowed {
		h.trace.Printf("auth: REJECT %q is not an active allowed_senders entry", user)
		// Log the rejected attempt to the mail log so operators can notice an
		// authenticated-but-unauthorized identity probing the trigger, in
		// addition to the database audit trail. %q escapes any control bytes in
		// the attacker-controlled From header to avoid log injection.
		h.logf("rejected unauthorized sender: client=%s sasl=%q from=%q", client, user, fromHeader)
		h.audit(ctx, core.AuditEntry{SASLUser: user, FromHeader: fromHeader, Outcome: core.OutcomeRejectedUnauthorized})
		return exitcode.NoPerm
	}

	// 4. Dispatch on the subject command.
	h.trace.Printf("auth: %q is allowed", user)
	cmd := mailmsg.ParseCommand(subject)
	h.trace.Printf("command: subject %q -> %s", subject, commandName(cmd))
	switch cmd.Kind {
	case mailmsg.CmdNew:
		return h.handleNew(ctx, user, domain, fromHeader)
	case mailmsg.CmdDestroy:
		return h.handleDestroy(ctx, user, fromHeader, cmd.Arg)
	case mailmsg.CmdList:
		return h.handleList(ctx, user, fromHeader)
	default: // CmdHelp
		h.sendAndAudit(ctx, user, mailmsg.BuildHelp(h.cfg.Mail.BotFrom, user),
			core.AuditEntry{SASLUser: user, FromHeader: fromHeader, Outcome: core.OutcomeHelp})
		return exitcode.OK
	}
}

// handleNew creates an alias (quota-guarded) redirecting to the authenticated
// identity, and sends the confirmation.
func (h *Handler) handleNew(ctx context.Context, user, domain, fromHeader string) int {
	h.trace.Printf("new: creating alias in %q for %q (mode %s)", domain, user, h.cfg.Alias.Mode)
	alias, err := h.store.CreateAlias(ctx, user, user, domain)
	if err != nil {
		h.trace.Printf("new: FAILED: %v", err)
	} else {
		h.trace.Printf("new: created %s -> %s", alias, user)
	}
	switch {
	case errors.Is(err, core.ErrRateLimited):
		// Permanent reject, silently: do NOT ask Postfix to retry (retry storm).
		h.audit(ctx, core.AuditEntry{SASLUser: user, FromHeader: fromHeader, Outcome: core.OutcomeRateLimited, Detail: err.Error()})
		return exitcode.NoPerm
	case errors.Is(err, core.ErrExhausted):
		h.audit(ctx, core.AuditEntry{SASLUser: user, FromHeader: fromHeader, Outcome: core.OutcomeError, Detail: err.Error()})
		return exitcode.TempFail
	case err != nil:
		h.audit(ctx, core.AuditEntry{SASLUser: user, FromHeader: fromHeader, Outcome: core.OutcomeError, Detail: err.Error()})
		return exitcode.TempFail
	}

	msg := mailmsg.BuildConfirmation(h.cfg.Mail.BotFrom, user, h.cfg.Mail.ConfirmationSubject, alias, user)
	h.sendAndAudit(ctx, user, msg, core.AuditEntry{SASLUser: user, FromHeader: fromHeader, Outcome: core.OutcomeCreated, Alias: alias})
	return exitcode.OK
}

// handleDestroy deactivates one of the sender's own aliases and replies with a
// confirmation or an explicit error.
func (h *Handler) handleDestroy(ctx context.Context, user, fromHeader, arg string) int {
	target := strings.ToLower(strings.TrimSpace(arg))

	// An over-long target can never be a valid address. Reject it before it is
	// echoed anywhere, and bound what is echoed: the destroy path is not
	// quota-guarded, so an unbounded target would let an authorized sender
	// write arbitrarily large values to audit_log.alias and to the reply
	// (CWE-770). Sanitize also replaces invalid UTF-8 from the raw Subject so
	// the audit INSERT cannot fail on it (CWE-176).
	if len(target) > mailmsg.MaxAddrLen {
		shown := mailmsg.Sanitize(target, mailmsg.MaxAddrLen)
		h.sendAndAudit(ctx, user, mailmsg.BuildError(h.cfg.Mail.BotFrom, user, "adresse d'alias invalide : "+shown+"…"),
			core.AuditEntry{SASLUser: user, FromHeader: fromHeader, Outcome: core.OutcomeDestroyFailed, Alias: shown, Detail: "invalid target: too long"})
		return exitcode.OK
	}
	target = mailmsg.Sanitize(target, mailmsg.MaxAddrLen)

	// Validate the target is a well-formed alias in a managed domain.
	if d := mailmsg.DomainOf(target); d == "" || !h.cfg.ManagesDomain(d) {
		h.sendAndAudit(ctx, user, mailmsg.BuildError(h.cfg.Mail.BotFrom, user, "adresse d'alias invalide : "+target),
			core.AuditEntry{SASLUser: user, FromHeader: fromHeader, Outcome: core.OutcomeDestroyFailed, Alias: target, Detail: "invalid target"})
		return exitcode.OK
	}

	h.trace.Printf("destroy: deactivating %q for %q", target, user)
	status, err := h.store.DeactivateAlias(ctx, target, user)
	h.trace.Printf("destroy: status=%s err=%v", deactivateName(status), err)
	if err != nil {
		h.audit(ctx, core.AuditEntry{SASLUser: user, FromHeader: fromHeader, Outcome: core.OutcomeError, Alias: target, Detail: err.Error()})
		return exitcode.TempFail
	}

	switch status {
	case core.DeactivateDone:
		h.sendAndAudit(ctx, user, mailmsg.BuildDestroyConfirmation(h.cfg.Mail.BotFrom, user, target),
			core.AuditEntry{SASLUser: user, FromHeader: fromHeader, Outcome: core.OutcomeDestroyed, Alias: target})
	case core.DeactivateNotFound:
		h.sendAndAudit(ctx, user, mailmsg.BuildError(h.cfg.Mail.BotFrom, user, "alias introuvable : "+target),
			core.AuditEntry{SASLUser: user, FromHeader: fromHeader, Outcome: core.OutcomeDestroyFailed, Alias: target, Detail: "not found"})
	case core.DeactivateNotOwned:
		h.sendAndAudit(ctx, user, mailmsg.BuildError(h.cfg.Mail.BotFrom, user, "cet alias ne vous appartient pas : "+target),
			core.AuditEntry{SASLUser: user, FromHeader: fromHeader, Outcome: core.OutcomeDestroyFailed, Alias: target, Detail: "not owned"})
	case core.DeactivateAlreadyInactive:
		h.sendAndAudit(ctx, user, mailmsg.BuildError(h.cfg.Mail.BotFrom, user, "alias déjà inactif : "+target),
			core.AuditEntry{SASLUser: user, FromHeader: fromHeader, Outcome: core.OutcomeDestroyFailed, Alias: target, Detail: "already inactive"})
	}
	return exitcode.OK
}

// maxListed caps how many aliases one 'list' reply shows (the most recent
// ones), so the reply size stays bounded whatever the per-sender quota.
const maxListed = 500

// handleList mails the sender the aliases they created, active or not, with
// their creation date. Only the sender's own aliases are listed.
func (h *Handler) handleList(ctx context.Context, user, fromHeader string) int {
	h.trace.Printf("list: listing aliases created by %q (max %d)", user, maxListed)
	aliases, total, err := h.store.ListAliases(ctx, user, maxListed)
	if err != nil {
		h.trace.Printf("list: FAILED: %v", err)
		h.audit(ctx, core.AuditEntry{SASLUser: user, FromHeader: fromHeader, Outcome: core.OutcomeError, Detail: err.Error()})
		return exitcode.TempFail
	}
	h.trace.Printf("list: %d alias(es), %d shown", total, len(aliases))
	h.sendAndAudit(ctx, user, mailmsg.BuildList(h.cfg.Mail.BotFrom, user, aliases, total),
		core.AuditEntry{SASLUser: user, FromHeader: fromHeader, Outcome: core.OutcomeListed, Detail: fmt.Sprintf("%d aliases", total)})
	return exitcode.OK
}

// sendAndAudit sends a message to an authorized sender and records the outcome.
// A send failure is logged (appended to the entry detail) but never fatal: any
// state change has already happened.
func (h *Handler) sendAndAudit(ctx context.Context, to string, msg []byte, e core.AuditEntry) {
	h.trace.Printf("mail: sending %d bytes from %s to %s", len(msg), h.cfg.Mail.BotFrom, to)
	if err := h.mailer.Send(ctx, h.cfg.Mail.BotFrom, []string{to}, msg); err != nil {
		h.trace.Printf("mail: send FAILED: %v", err)
		if e.Detail != "" {
			e.Detail += "; "
		}
		e.Detail += "send failed: " + err.Error()
	} else {
		h.trace.Printf("mail: sent")
	}
	h.audit(ctx, e)
}

// audit records an attempt on a best-effort basis.
func (h *Handler) audit(ctx context.Context, e core.AuditEntry) {
	err := h.store.LogAudit(ctx, e)
	if err != nil {
		h.trace.Printf("audit: write FAILED (%s): %v", e.Outcome, err)
		return
	}
	h.trace.Printf("audit: recorded outcome=%s alias=%q detail=%q", e.Outcome, e.Alias, e.Detail)
}

// commandName describes a parsed command for the trace.
func commandName(c mailmsg.Command) string {
	switch c.Kind {
	case mailmsg.CmdNew:
		return "new"
	case mailmsg.CmdDestroy:
		return "destroy " + c.Arg
	case mailmsg.CmdList:
		return "list"
	}
	return "help"
}

// deactivateName describes a DeactivateStatus for the trace.
func deactivateName(s core.DeactivateStatus) string {
	switch s {
	case core.DeactivateDone:
		return "done"
	case core.DeactivateNotFound:
		return "not found"
	case core.DeactivateNotOwned:
		return "not owned"
	case core.DeactivateAlreadyInactive:
		return "already inactive"
	}
	return fmt.Sprintf("unknown(%d)", int(s))
}

// logf writes one operational log line to the handler's log sink. It is the
// real-time counterpart to the database audit trail and is best-effort. The
// program identity (tag) is added by the sink — syslog in production — so no
// prefix is written here.
func (h *Handler) logf(format string, args ...any) {
	if h.logw == nil {
		return
	}
	fmt.Fprintf(h.logw, format+"\n", args...)
}

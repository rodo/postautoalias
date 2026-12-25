package handler

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/rodo/postautoalias/internal/config"
	"github.com/rodo/postautoalias/internal/core"
	"github.com/rodo/postautoalias/internal/exitcode"
	"github.com/rodo/postautoalias/internal/mailmsg"
	"github.com/rodo/postautoalias/internal/trace"
)

// --- fakes ---

type fakeStore struct {
	allowed       bool
	allowedErr    error
	createFn      func(ctx context.Context, createdBy, destination, domain string) (string, error)
	destroyStatus core.DeactivateStatus
	destroyErr    error
	destroyCalls  int
	listAliases   []core.AliasInfo
	listTotal     int
	listErr       error
	listOwner     string
	listLimit     int
	audits        []core.AuditEntry
}

func (f *fakeStore) IsAllowed(_ context.Context, _ string) (bool, error) {
	return f.allowed, f.allowedErr
}

func (f *fakeStore) CreateAlias(ctx context.Context, createdBy, destination, domain string) (string, error) {
	return f.createFn(ctx, createdBy, destination, domain)
}

func (f *fakeStore) DeactivateAlias(_ context.Context, _, _ string) (core.DeactivateStatus, error) {
	f.destroyCalls++
	return f.destroyStatus, f.destroyErr
}

func (f *fakeStore) ListAliases(_ context.Context, owner string, limit int) ([]core.AliasInfo, int, error) {
	f.listOwner, f.listLimit = owner, limit
	return f.listAliases, f.listTotal, f.listErr
}

func (f *fakeStore) LogAudit(_ context.Context, e core.AuditEntry) error {
	f.audits = append(f.audits, e)
	return nil
}

func (f *fakeStore) lastOutcome() core.Outcome {
	if len(f.audits) == 0 {
		return ""
	}
	return f.audits[len(f.audits)-1].Outcome
}

type fakeMailer struct {
	sent int
	err  error
	last []byte
}

func (m *fakeMailer) Send(_ context.Context, _ string, _ []string, msg []byte) error {
	m.sent++
	m.last = msg
	return m.err
}

func testConfig() *config.Config {
	c := &config.Config{ManagedDomains: []string{"exemple.com"}}
	c.Mail.BotFrom = "bot@exemple.com"
	c.Mail.ConfirmationSubject = "Votre nouvel alias : {alias}"
	return c
}

func okCreate(_ string) func(context.Context, string, string, string) (string, error) {
	return func(_ context.Context, _, _, domain string) (string, error) {
		return "a1b2c3d4@" + domain, nil
	}
}

// input builds an Input with the given subject in the raw message.
func input(sasl, domain, subject string) Input {
	raw := "From: " + sasl + "\r\nSubject: " + subject + "\r\n\r\ncorps\r\n"
	return Input{SASLUser: sasl, Domain: domain, Raw: []byte(raw)}
}

// --- gate: no mail to unauthenticated / unauthorized / wrong domain ---

func TestHandleUnauthenticated(t *testing.T) {
	store := &fakeStore{}
	mailer := &fakeMailer{}
	h := New(testConfig(), store, mailer)
	var logbuf bytes.Buffer
	h.logw = &logbuf

	in := input("", "exemple.com", "new")
	in.ClientAddr = "203.0.113.8"
	code := h.Handle(context.Background(), in)

	// OK (silent discard), not NoPerm: the envelope sender may be forged, and a
	// non-zero exit after Postfix has queued the message would bounce to it
	// (backscatter, CWE-406). The message is dropped and only audited.
	if code != exitcode.OK {
		t.Errorf("code = %d, want %d (silent discard, no bounce)", code, exitcode.OK)
	}
	if store.lastOutcome() != core.OutcomeRejectedUnauth {
		t.Errorf("outcome = %q, want %q", store.lastOutcome(), core.OutcomeRejectedUnauth)
	}
	if mailer.sent != 0 {
		t.Errorf("no mail to unauthenticated sender, sent = %d", mailer.sent)
	}
	// Silent to the sender, but still logged locally (with the client IP) for
	// operators and fail2ban.
	if got := logbuf.String(); !strings.Contains(got, "rejected unauthenticated sender") ||
		!strings.Contains(got, "client=203.0.113.8") {
		t.Errorf("missing log line: %q", got)
	}
}

func TestHandleMalformedIdentityIsSilentlyDiscarded(t *testing.T) {
	store := &fakeStore{allowed: true, createFn: okCreate("")}
	mailer := &fakeMailer{}
	h := New(testConfig(), store, mailer)
	var logbuf bytes.Buffer
	h.logw = &logbuf

	// A control byte in the SASL identity would be smuggled into the To: header
	// and the sendmail argv. It must never reach the store or the mailer.
	in := input("jean@exemple.com\r\nBcc: victim@elsewhere.com", "exemple.com", "new")
	in.ClientAddr = "203.0.113.9"
	code := h.Handle(context.Background(), in)

	if code != exitcode.OK {
		t.Errorf("code = %d, want %d (silent discard, no bounce)", code, exitcode.OK)
	}
	if mailer.sent != 0 {
		t.Errorf("no mail for a malformed identity, sent = %d", mailer.sent)
	}
	if store.lastOutcome() != core.OutcomeError {
		t.Errorf("outcome = %q, want %q", store.lastOutcome(), core.OutcomeError)
	}
	if got := logbuf.String(); !strings.Contains(got, "rejected malformed sender identity") ||
		!strings.Contains(got, "client=203.0.113.9") || strings.Contains(got, "\n\r") {
		t.Errorf("missing/injectable log line: %q", got)
	}
}

func TestHandleUnmanagedDomain(t *testing.T) {
	store := &fakeStore{allowed: true, createFn: okCreate("")}
	mailer := &fakeMailer{}
	h := New(testConfig(), store, mailer)

	code := h.Handle(context.Background(), input("jean@autre.com", "autre.com", "new"))

	if code != exitcode.NoPerm {
		t.Errorf("code = %d, want %d", code, exitcode.NoPerm)
	}
	if mailer.sent != 0 {
		t.Errorf("no mail for unmanaged domain, sent = %d", mailer.sent)
	}
}

// An allowed user of one managed domain must not create aliases in another
// managed domain by writing to its trigger address (CWE-863).
func TestHandleCrossDomainRejected(t *testing.T) {
	cases := []struct{ name, sasl string }{
		{"other managed domain", "jean@exemple.com"},
		{"identity without domain", "jean"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			created := false
			store := &fakeStore{allowed: true, createFn: func(context.Context, string, string, string) (string, error) {
				created = true
				return "x@autre.fr", nil
			}}
			mailer := &fakeMailer{}
			cfg := testConfig()
			cfg.ManagedDomains = []string{"exemple.com", "autre.fr"}
			h := New(cfg, store, mailer)
			var logbuf bytes.Buffer
			h.logw = &logbuf

			code := h.Handle(context.Background(), input(tc.sasl, "autre.fr", "new"))

			if code != exitcode.NoPerm {
				t.Errorf("code = %d, want %d", code, exitcode.NoPerm)
			}
			if created {
				t.Error("an alias was created in a foreign domain")
			}
			if mailer.sent != 0 {
				t.Errorf("no mail for a cross-domain request, sent = %d", mailer.sent)
			}
			if store.lastOutcome() != core.OutcomeError {
				t.Errorf("outcome = %q, want %q", store.lastOutcome(), core.OutcomeError)
			}
			if !strings.Contains(logbuf.String(), "rejected cross-domain request") {
				t.Errorf("missing log line: %q", logbuf.String())
			}
		})
	}
}

// The domain comparison is case-insensitive on both sides.
func TestHandleSameDomainCaseInsensitive(t *testing.T) {
	store := &fakeStore{allowed: true, createFn: okCreate("")}
	mailer := &fakeMailer{}
	h := New(testConfig(), store, mailer)

	code := h.Handle(context.Background(), input("Jean@Exemple.COM", "EXEMPLE.com", "new"))

	if code != exitcode.OK {
		t.Errorf("code = %d, want %d", code, exitcode.OK)
	}
	if store.lastOutcome() != core.OutcomeCreated {
		t.Errorf("outcome = %q, want %q", store.lastOutcome(), core.OutcomeCreated)
	}
}

func TestHandleNotAllowed(t *testing.T) {
	store := &fakeStore{allowed: false}
	mailer := &fakeMailer{}
	h := New(testConfig(), store, mailer)
	var logbuf bytes.Buffer
	h.logw = &logbuf

	in := input("jean@exemple.com", "exemple.com", "new")
	in.ClientAddr = "203.0.113.7"
	code := h.Handle(context.Background(), in)

	if code != exitcode.NoPerm {
		t.Errorf("code = %d, want %d", code, exitcode.NoPerm)
	}
	if store.lastOutcome() != core.OutcomeRejectedUnauthorized {
		t.Errorf("outcome = %q, want %q", store.lastOutcome(), core.OutcomeRejectedUnauthorized)
	}
	if mailer.sent != 0 {
		t.Errorf("no mail to unauthorized sender, sent = %d", mailer.sent)
	}
	// An unauthorized attempt must also be logged, with the client IP so
	// fail2ban can ban the source.
	if got := logbuf.String(); !strings.Contains(got, "rejected unauthorized sender") ||
		!strings.Contains(got, "client=203.0.113.7") ||
		!strings.Contains(got, `sasl="jean@exemple.com"`) {
		t.Errorf("missing/unexpected log line: %q", got)
	}
}

func TestHandleStoreErrorIsTempFail(t *testing.T) {
	store := &fakeStore{allowed: true, allowedErr: errors.New("db down")}
	h := New(testConfig(), store, &fakeMailer{})

	code := h.Handle(context.Background(), input("jean@exemple.com", "exemple.com", "new"))

	if code != exitcode.TempFail {
		t.Errorf("code = %d, want %d", code, exitcode.TempFail)
	}
}

// --- help ---

func TestHandleHelpOnEmptySubject(t *testing.T) {
	store := &fakeStore{allowed: true}
	mailer := &fakeMailer{}
	h := New(testConfig(), store, mailer)

	code := h.Handle(context.Background(), input("jean@exemple.com", "exemple.com", ""))

	if code != exitcode.OK {
		t.Errorf("code = %d, want %d", code, exitcode.OK)
	}
	if store.lastOutcome() != core.OutcomeHelp {
		t.Errorf("outcome = %q, want %q", store.lastOutcome(), core.OutcomeHelp)
	}
	if mailer.sent != 1 {
		t.Errorf("help mail should be sent once, sent = %d", mailer.sent)
	}
}

func TestHandleHelpOnUnknownCommand(t *testing.T) {
	store := &fakeStore{allowed: true}
	mailer := &fakeMailer{}
	h := New(testConfig(), store, mailer)

	code := h.Handle(context.Background(), input("jean@exemple.com", "exemple.com", "please make me an alias"))

	if code != exitcode.OK || store.lastOutcome() != core.OutcomeHelp || mailer.sent != 1 {
		t.Errorf("unknown command -> help; code=%d outcome=%q sent=%d", code, store.lastOutcome(), mailer.sent)
	}
}

// --- new ---

func TestHandleNew(t *testing.T) {
	store := &fakeStore{allowed: true, createFn: okCreate("")}
	mailer := &fakeMailer{}
	h := New(testConfig(), store, mailer)

	code := h.Handle(context.Background(), input("Jean@Exemple.com", "exemple.com", "new"))

	if code != exitcode.OK {
		t.Errorf("code = %d, want %d", code, exitcode.OK)
	}
	if store.lastOutcome() != core.OutcomeCreated {
		t.Errorf("outcome = %q, want %q", store.lastOutcome(), core.OutcomeCreated)
	}
	if mailer.sent != 1 {
		t.Errorf("confirmation mail sent = %d, want 1", mailer.sent)
	}
	if last := store.audits[len(store.audits)-1]; last.Alias == "" {
		t.Error("created audit entry should record the alias")
	}
}

func TestHandleTraceNew(t *testing.T) {
	store := &fakeStore{allowed: true, createFn: okCreate("")}
	h := New(testConfig(), store, &fakeMailer{})
	var buf bytes.Buffer
	h.SetTrace(trace.To(&buf))

	h.Handle(context.Background(), input("jean@exemple.com", "exemple.com", "new"))

	out := buf.String()
	for _, want := range []string{
		"message: parsed",
		`identity: sasl_username="jean@exemple.com"`,
		`domain: "exemple.com" is managed`,
		`auth: "jean@exemple.com" is allowed`,
		"-> new",
		"new: created ",
		"mail: sending ",
		"mail: sent",
		"audit: recorded outcome=created",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("trace lacks %q:\n%s", want, out)
		}
	}
}

func TestHandleTraceReject(t *testing.T) {
	h := New(testConfig(), &fakeStore{allowed: false}, &fakeMailer{})
	h.logw = nil
	var buf bytes.Buffer
	h.SetTrace(trace.To(&buf))

	h.Handle(context.Background(), input("jean@exemple.com", "exemple.com", "new"))

	if !strings.Contains(buf.String(), "auth: REJECT") {
		t.Errorf("trace lacks the rejection:\n%s", buf.String())
	}
}

func TestHandleNoTraceByDefault(t *testing.T) {
	h := New(testConfig(), &fakeStore{allowed: true, createFn: okCreate("")}, &fakeMailer{})
	h.Handle(context.Background(), input("jean@exemple.com", "exemple.com", "new")) // must not panic
}

func TestHandleNewCaseInsensitive(t *testing.T) {
	store := &fakeStore{allowed: true, createFn: okCreate("")}
	h := New(testConfig(), store, &fakeMailer{})

	if code := h.Handle(context.Background(), input("jean@exemple.com", "exemple.com", "NEW")); code != exitcode.OK {
		t.Errorf("'NEW' should be accepted, code = %d", code)
	}
	if store.lastOutcome() != core.OutcomeCreated {
		t.Errorf("outcome = %q, want %q", store.lastOutcome(), core.OutcomeCreated)
	}
}

func TestHandleNewRateLimited(t *testing.T) {
	store := &fakeStore{
		allowed: true,
		createFn: func(context.Context, string, string, string) (string, error) {
			return "", core.ErrRateLimited
		},
	}
	mailer := &fakeMailer{}
	h := New(testConfig(), store, mailer)

	code := h.Handle(context.Background(), input("jean@exemple.com", "exemple.com", "new"))

	if code != exitcode.NoPerm {
		t.Errorf("code = %d, want %d (silent permanent reject)", code, exitcode.NoPerm)
	}
	if store.lastOutcome() != core.OutcomeRateLimited {
		t.Errorf("outcome = %q, want %q", store.lastOutcome(), core.OutcomeRateLimited)
	}
	if mailer.sent != 0 {
		t.Errorf("rate-limited new must not send mail, sent = %d", mailer.sent)
	}
}

func TestHandleNewConfirmationFailureIsNotFatal(t *testing.T) {
	store := &fakeStore{allowed: true, createFn: okCreate("")}
	mailer := &fakeMailer{err: errors.New("sendmail boom")}
	h := New(testConfig(), store, mailer)

	code := h.Handle(context.Background(), input("jean@exemple.com", "exemple.com", "new"))

	if code != exitcode.OK {
		t.Errorf("code = %d, want %d", code, exitcode.OK)
	}
	if store.lastOutcome() != core.OutcomeCreated {
		t.Errorf("outcome = %q, want %q", store.lastOutcome(), core.OutcomeCreated)
	}
}

// --- destroy ---

func TestHandleDestroySuccess(t *testing.T) {
	store := &fakeStore{allowed: true, destroyStatus: core.DeactivateDone}
	mailer := &fakeMailer{}
	h := New(testConfig(), store, mailer)

	code := h.Handle(context.Background(), input("jean@exemple.com", "exemple.com", "destroy a1b2c3d4@exemple.com"))

	if code != exitcode.OK {
		t.Errorf("code = %d, want %d", code, exitcode.OK)
	}
	if store.lastOutcome() != core.OutcomeDestroyed {
		t.Errorf("outcome = %q, want %q", store.lastOutcome(), core.OutcomeDestroyed)
	}
	if mailer.sent != 1 {
		t.Errorf("destroy confirmation sent = %d, want 1", mailer.sent)
	}
}

func TestHandleDestroyFailures(t *testing.T) {
	cases := []struct {
		name   string
		status core.DeactivateStatus
	}{
		{"not found", core.DeactivateNotFound},
		{"not owned", core.DeactivateNotOwned},
		{"already inactive", core.DeactivateAlreadyInactive},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := &fakeStore{allowed: true, destroyStatus: tc.status}
			mailer := &fakeMailer{}
			h := New(testConfig(), store, mailer)

			code := h.Handle(context.Background(), input("jean@exemple.com", "exemple.com", "destroy a1b2c3d4@exemple.com"))

			if code != exitcode.OK {
				t.Errorf("code = %d, want %d", code, exitcode.OK)
			}
			if store.lastOutcome() != core.OutcomeDestroyFailed {
				t.Errorf("outcome = %q, want %q", store.lastOutcome(), core.OutcomeDestroyFailed)
			}
			if mailer.sent != 1 {
				t.Errorf("explicit error mail sent = %d, want 1", mailer.sent)
			}
		})
	}
}

func TestHandleDestroyInvalidTargetSkipsStore(t *testing.T) {
	store := &fakeStore{allowed: true}
	mailer := &fakeMailer{}
	h := New(testConfig(), store, mailer)

	// Target not an address in a managed domain.
	code := h.Handle(context.Background(), input("jean@exemple.com", "exemple.com", "destroy notanalias"))

	if code != exitcode.OK {
		t.Errorf("code = %d, want %d", code, exitcode.OK)
	}
	if store.destroyCalls != 0 {
		t.Errorf("store.DeactivateAlias must not be called for an invalid target, calls = %d", store.destroyCalls)
	}
	if store.lastOutcome() != core.OutcomeDestroyFailed || mailer.sent != 1 {
		t.Errorf("invalid target -> error mail; outcome=%q sent=%d", store.lastOutcome(), mailer.sent)
	}
}

func TestHandleDestroyStoreErrorIsTempFail(t *testing.T) {
	store := &fakeStore{allowed: true, destroyErr: errors.New("db down")}
	h := New(testConfig(), store, &fakeMailer{})

	code := h.Handle(context.Background(), input("jean@exemple.com", "exemple.com", "destroy a1b2c3d4@exemple.com"))

	if code != exitcode.TempFail {
		t.Errorf("code = %d, want %d", code, exitcode.TempFail)
	}
}

func TestHandleDestroyOverlongTargetIsBounded(t *testing.T) {
	store := &fakeStore{allowed: true}
	mailer := &fakeMailer{}
	h := New(testConfig(), store, mailer)

	// Well past any valid address, and in a managed domain so only the length
	// check can reject it (CWE-770).
	huge := strings.Repeat("a", 10000) + "@exemple.com"
	code := h.Handle(context.Background(), input("jean@exemple.com", "exemple.com", "destroy "+huge))

	if code != exitcode.OK {
		t.Errorf("code = %d, want %d", code, exitcode.OK)
	}
	if store.destroyCalls != 0 {
		t.Errorf("store.DeactivateAlias must not be called for an over-long target, calls = %d", store.destroyCalls)
	}
	if store.lastOutcome() != core.OutcomeDestroyFailed || mailer.sent != 1 {
		t.Errorf("over-long target -> error mail; outcome=%q sent=%d", store.lastOutcome(), mailer.sent)
	}
	if got := len(store.audits[len(store.audits)-1].Alias); got > mailmsg.MaxAddrLen {
		t.Errorf("audited alias length = %d, want <= %d", got, mailmsg.MaxAddrLen)
	}
}

func TestHandleDestroyInvalidUTF8TargetIsSanitized(t *testing.T) {
	store := &fakeStore{allowed: true}
	h := New(testConfig(), store, &fakeMailer{})

	h.Handle(context.Background(), input("jean@exemple.com", "exemple.com", "destroy a\xff@nope.example"))

	if a := store.audits[len(store.audits)-1].Alias; !utf8.ValidString(a) {
		t.Errorf("audited alias is not valid UTF-8: %q", a)
	}
}

// --- list ---

func TestHandleList(t *testing.T) {
	created := time.Date(2026, 12, 24, 9, 30, 0, 0, time.UTC)
	store := &fakeStore{allowed: true, listTotal: 2, listAliases: []core.AliasInfo{
		{Alias: "jean-pomme-12@exemple.com", CreatedAt: created, Active: true},
		{Alias: "a1b2c3d4@exemple.com", CreatedAt: created.Add(-48 * time.Hour), Active: false},
	}}
	mailer := &fakeMailer{}
	h := New(testConfig(), store, mailer)

	code := h.Handle(context.Background(), input("Jean@Exemple.com", "exemple.com", "LIST"))

	if code != exitcode.OK {
		t.Errorf("code = %d, want %d", code, exitcode.OK)
	}
	// Only the authenticated identity's own aliases are requested, bounded.
	if store.listOwner != "jean@exemple.com" || store.listLimit != maxListed {
		t.Errorf("ListAliases(%q, %d), want (%q, %d)", store.listOwner, store.listLimit, "jean@exemple.com", maxListed)
	}
	if store.lastOutcome() != core.OutcomeListed {
		t.Errorf("outcome = %q, want %q", store.lastOutcome(), core.OutcomeListed)
	}
	if mailer.sent != 1 {
		t.Fatalf("list reply sent = %d, want 1", mailer.sent)
	}
	got := string(mailer.last)
	for _, want := range []string{"To: jean@exemple.com", "Subject: Vos alias (2)",
		"jean-pomme-12@exemple.com", "2026-12-24 09:30 UTC", "a1b2c3d4@exemple.com", "inactif"} {
		if !strings.Contains(got, want) {
			t.Errorf("reply missing %q:\n%s", want, got)
		}
	}
}

func TestHandleListStoreErrorIsTempFail(t *testing.T) {
	store := &fakeStore{allowed: true, listErr: errors.New("db down")}
	mailer := &fakeMailer{}
	h := New(testConfig(), store, mailer)

	code := h.Handle(context.Background(), input("jean@exemple.com", "exemple.com", "list"))

	if code != exitcode.TempFail {
		t.Errorf("code = %d, want %d", code, exitcode.TempFail)
	}
	if mailer.sent != 0 {
		t.Errorf("no mail on store error, sent = %d", mailer.sent)
	}
	if store.lastOutcome() != core.OutcomeError {
		t.Errorf("outcome = %q, want %q", store.lastOutcome(), core.OutcomeError)
	}
}

func TestHandleListNotAllowedIsSilent(t *testing.T) {
	store := &fakeStore{allowed: false}
	mailer := &fakeMailer{}
	h := New(testConfig(), store, mailer)
	h.logw = &bytes.Buffer{}

	code := h.Handle(context.Background(), input("jean@exemple.com", "exemple.com", "list"))

	if code != exitcode.NoPerm {
		t.Errorf("code = %d, want %d", code, exitcode.NoPerm)
	}
	if mailer.sent != 0 || store.listOwner != "" {
		t.Errorf("unauthorized sender must not list: sent = %d, listOwner = %q", mailer.sent, store.listOwner)
	}
}

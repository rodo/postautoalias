package handler

import (
	"context"
	"errors"
	"testing"

	"github.com/rquiedeville/postautoalias/internal/config"
	"github.com/rquiedeville/postautoalias/internal/core"
	"github.com/rquiedeville/postautoalias/internal/exitcode"
)

// --- fakes ---

type fakeStore struct {
	allowed    bool
	allowedErr error
	createFn   func(ctx context.Context, createdBy, destination, domain string) (string, error)
	audits     []core.AuditEntry
}

func (f *fakeStore) IsAllowed(_ context.Context, _ string) (bool, error) {
	return f.allowed, f.allowedErr
}

func (f *fakeStore) CreateAlias(ctx context.Context, createdBy, destination, domain string) (string, error) {
	return f.createFn(ctx, createdBy, destination, domain)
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
}

func (m *fakeMailer) Send(_ context.Context, _ string, _ []string, _ []byte) error {
	m.sent++
	return m.err
}

func testConfig() *config.Config {
	c := &config.Config{ManagedDomains: []string{"exemple.com"}}
	c.Mail.BotFrom = "bot@exemple.com"
	c.Mail.ConfirmationSubject = "Votre nouvel alias : {alias}"
	return c
}

func okCreate(string) func(context.Context, string, string, string) (string, error) {
	return func(_ context.Context, _, _, domain string) (string, error) {
		return "a1b2c3d4@" + domain, nil
	}
}

// --- tests ---

func TestHandleUnauthenticated(t *testing.T) {
	store := &fakeStore{}
	mailer := &fakeMailer{}
	h := New(testConfig(), store, mailer)

	code := h.Handle(context.Background(), Input{SASLUser: "", Domain: "exemple.com"})

	if code != exitcode.NoPerm {
		t.Errorf("code = %d, want %d", code, exitcode.NoPerm)
	}
	if store.lastOutcome() != core.OutcomeRejectedUnauth {
		t.Errorf("outcome = %q, want %q", store.lastOutcome(), core.OutcomeRejectedUnauth)
	}
	if mailer.sent != 0 {
		t.Errorf("mailer should not send on reject, sent = %d", mailer.sent)
	}
}

func TestHandleUnmanagedDomain(t *testing.T) {
	store := &fakeStore{allowed: true, createFn: okCreate("")}
	h := New(testConfig(), store, &fakeMailer{})

	code := h.Handle(context.Background(), Input{SASLUser: "jean@autre.com", Domain: "autre.com"})

	if code != exitcode.NoPerm {
		t.Errorf("code = %d, want %d", code, exitcode.NoPerm)
	}
}

func TestHandleNotAllowed(t *testing.T) {
	store := &fakeStore{allowed: false}
	h := New(testConfig(), store, &fakeMailer{})

	code := h.Handle(context.Background(), Input{SASLUser: "jean@exemple.com", Domain: "exemple.com"})

	if code != exitcode.NoPerm {
		t.Errorf("code = %d, want %d", code, exitcode.NoPerm)
	}
	if store.lastOutcome() != core.OutcomeRejectedUnauthorized {
		t.Errorf("outcome = %q, want %q", store.lastOutcome(), core.OutcomeRejectedUnauthorized)
	}
}

func TestHandleRateLimited(t *testing.T) {
	store := &fakeStore{
		allowed: true,
		createFn: func(context.Context, string, string, string) (string, error) {
			return "", core.ErrRateLimited
		},
	}
	mailer := &fakeMailer{}
	h := New(testConfig(), store, mailer)

	code := h.Handle(context.Background(), Input{SASLUser: "jean@exemple.com", Domain: "exemple.com"})

	if code != exitcode.NoPerm {
		t.Errorf("code = %d, want %d (permanent reject, no retry storm)", code, exitcode.NoPerm)
	}
	if store.lastOutcome() != core.OutcomeRateLimited {
		t.Errorf("outcome = %q, want %q", store.lastOutcome(), core.OutcomeRateLimited)
	}
	if mailer.sent != 0 {
		t.Errorf("mailer should not send when rate limited, sent = %d", mailer.sent)
	}
}

func TestHandleStoreErrorIsTempFail(t *testing.T) {
	store := &fakeStore{allowed: true, allowedErr: errors.New("db down")}
	h := New(testConfig(), store, &fakeMailer{})

	code := h.Handle(context.Background(), Input{SASLUser: "jean@exemple.com", Domain: "exemple.com"})

	if code != exitcode.TempFail {
		t.Errorf("code = %d, want %d", code, exitcode.TempFail)
	}
}

func TestHandleSuccess(t *testing.T) {
	store := &fakeStore{allowed: true, createFn: okCreate("")}
	mailer := &fakeMailer{}
	h := New(testConfig(), store, mailer)

	code := h.Handle(context.Background(), Input{SASLUser: "Jean@Exemple.com", Domain: "exemple.com"})

	if code != exitcode.OK {
		t.Errorf("code = %d, want %d", code, exitcode.OK)
	}
	if store.lastOutcome() != core.OutcomeCreated {
		t.Errorf("outcome = %q, want %q", store.lastOutcome(), core.OutcomeCreated)
	}
	if mailer.sent != 1 {
		t.Errorf("mailer sent = %d, want 1", mailer.sent)
	}
	last := store.audits[len(store.audits)-1]
	if last.Alias == "" {
		t.Error("created audit entry should record the alias")
	}
}

func TestHandleSuccessEvenIfConfirmationFails(t *testing.T) {
	store := &fakeStore{allowed: true, createFn: okCreate("")}
	mailer := &fakeMailer{err: errors.New("sendmail boom")}
	h := New(testConfig(), store, mailer)

	code := h.Handle(context.Background(), Input{SASLUser: "jean@exemple.com", Domain: "exemple.com"})

	// The alias exists; a confirmation failure must not bounce the message.
	if code != exitcode.OK {
		t.Errorf("code = %d, want %d", code, exitcode.OK)
	}
	if store.lastOutcome() != core.OutcomeCreated {
		t.Errorf("outcome = %q, want %q", store.lastOutcome(), core.OutcomeCreated)
	}
}

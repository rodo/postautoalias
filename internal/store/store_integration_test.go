//go:build integration

// Integration tests for the PostgreSQL store. They require a running database
// and are gated behind the `integration` build tag so the default `go test`
// never needs one. Point POSTAUTOALIAS_TEST_DSN at a throwaway database:
//
//	POSTAUTOALIAS_TEST_DSN='postgres://user:pass@localhost:5432/db?sslmode=disable' \
//	  go test -tags=integration ./internal/store/...
//
// WARNING: the helper TRUNCATEs the tables between tests — use a disposable DB.
package store

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/rodo/postautoalias/internal/config"
	"github.com/rodo/postautoalias/internal/core"
)

const migrationsGlob = "../../migrations/*.sql"

func newTestStore(t *testing.T, mutate func(*config.Config)) (*Store, *pgxpool.Pool) {
	t.Helper()
	dsn := os.Getenv("POSTAUTOALIAS_TEST_DSN")
	if dsn == "" {
		t.Skip("POSTAUTOALIAS_TEST_DSN not set; skipping integration tests")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(pool.Close)

	// Apply every migration in filename order. All are idempotent, so the
	// harness can re-run them on a persistent database between tests.
	files, err := filepath.Glob(migrationsGlob)
	if err != nil {
		t.Fatalf("glob migrations: %v", err)
	}
	sort.Strings(files)
	for _, f := range files {
		sql, err := os.ReadFile(f)
		if err != nil {
			t.Fatalf("read migration %s: %v", f, err)
		}
		// pgx uses the simple protocol when no args are passed, allowing the
		// multi-statement migration to run in one call.
		if _, err := pool.Exec(ctx, string(sql)); err != nil {
			t.Fatalf("apply migration %s: %v", f, err)
		}
	}
	if _, err := pool.Exec(ctx, `TRUNCATE aliases, allowed_senders, audit_log RESTART IDENTITY`); err != nil {
		t.Fatalf("truncate: %v", err)
	}

	cfg := defaultTestConfig()
	if mutate != nil {
		mutate(cfg)
	}
	return New(pool, cfg), pool
}

func defaultTestConfig() *config.Config {
	c := &config.Config{ManagedDomains: []string{"exemple.com"}}
	c.Alias.Length = 8
	c.Alias.Charset = "abcdefghijklmnopqrstuvwxyz0123456789"
	c.Alias.MaxAttempts = 5
	c.Mail.BotFrom = "bot@exemple.com"
	// Rate limits all 0 => unlimited unless a test overrides them.
	return c
}

func countAliases(t *testing.T, pool *pgxpool.Pool) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(context.Background(), `SELECT count(*) FROM aliases`).Scan(&n); err != nil {
		t.Fatalf("count aliases: %v", err)
	}
	return n
}

func TestIntegrationIsAllowed(t *testing.T) {
	s, pool := newTestStore(t, nil)
	ctx := context.Background()

	_, err := pool.Exec(ctx,
		`INSERT INTO allowed_senders (address, active) VALUES ($1, TRUE), ($2, FALSE)`,
		"jean@exemple.com", "pierre@exemple.com")
	if err != nil {
		t.Fatalf("seed allowed_senders: %v", err)
	}

	cases := map[string]bool{
		"jean@exemple.com":    true,  // active
		"pierre@exemple.com":  false, // inactive
		"inconnu@exemple.com": false, // absent
	}
	for addr, want := range cases {
		got, err := s.IsAllowed(ctx, addr)
		if err != nil {
			t.Fatalf("IsAllowed(%q): %v", addr, err)
		}
		if got != want {
			t.Errorf("IsAllowed(%q) = %v, want %v", addr, got, want)
		}
	}
}

func TestIntegrationCreateAliasSuccess(t *testing.T) {
	s, pool := newTestStore(t, nil)
	ctx := context.Background()

	alias, err := s.CreateAlias(ctx, "jean@exemple.com", "jean@exemple.com", "exemple.com")
	if err != nil {
		t.Fatalf("CreateAlias: %v", err)
	}
	wantSuffix := "@exemple.com"
	if len(alias) != s.cfg.Alias.Length+len(wantSuffix) || alias[len(alias)-len(wantSuffix):] != wantSuffix {
		t.Errorf("alias %q does not match <%d chars>%s", alias, s.cfg.Alias.Length, wantSuffix)
	}

	var dest, createdBy string
	err = pool.QueryRow(ctx,
		`SELECT destination, created_by FROM aliases WHERE alias = $1`, alias).Scan(&dest, &createdBy)
	if err != nil {
		t.Fatalf("read back alias: %v", err)
	}
	if dest != "jean@exemple.com" || createdBy != "jean@exemple.com" {
		t.Errorf("row = dest %q / created_by %q", dest, createdBy)
	}
}

func TestIntegrationUniqueCollisionExhausts(t *testing.T) {
	// Tiny space (charset "ab", length 1 => 2 possible local-parts) forces a
	// collision after both are taken, exercising the retry loop and ErrExhausted.
	s, pool := newTestStore(t, func(c *config.Config) {
		c.Alias.Charset = "ab"
		c.Alias.Length = 1
		c.Alias.MaxAttempts = 5
	})
	ctx := context.Background()

	for i := 0; i < 2; i++ {
		if _, err := s.CreateAlias(ctx, "jean@exemple.com", "jean@exemple.com", "exemple.com"); err != nil {
			t.Fatalf("create #%d: unexpected error: %v", i+1, err)
		}
	}
	if n := countAliases(t, pool); n != 2 {
		t.Fatalf("expected 2 aliases (a@, b@), got %d", n)
	}

	_, err := s.CreateAlias(ctx, "jean@exemple.com", "jean@exemple.com", "exemple.com")
	if !errors.Is(err, core.ErrExhausted) {
		t.Errorf("err = %v, want ErrExhausted", err)
	}
	if n := countAliases(t, pool); n != 2 {
		t.Errorf("exhausted attempt must not insert; count = %d, want 2", n)
	}
}

func TestIntegrationCreateAliasWordMode(t *testing.T) {
	s, pool := newTestStore(t, func(c *config.Config) { c.Alias.Mode = config.ModeWord })
	ctx := context.Background()

	re := regexp.MustCompile(`^jean-[a-z]{3,6}-([a-z]{3,6}|[0-9]{2})@exemple\.com$`)
	for i := 0; i < 20; i++ {
		a, err := s.CreateAlias(ctx, "jean@exemple.com", "jean@exemple.com", "exemple.com")
		if err != nil {
			t.Fatalf("create #%d: %v", i+1, err)
		}
		if !re.MatchString(a) {
			t.Fatalf("alias %q is not a readable alias", a)
		}
	}
	if n := countAliases(t, pool); n != 20 {
		t.Fatalf("count = %d, want 20", n)
	}
}

func TestIntegrationRateLimitPerSender(t *testing.T) {
	s, pool := newTestStore(t, func(c *config.Config) {
		c.RateLimits.PerSender.Hour = 2 // only the hour window is constrained
	})
	ctx := context.Background()

	for i := 0; i < 2; i++ {
		if _, err := s.CreateAlias(ctx, "jean@exemple.com", "jean@exemple.com", "exemple.com"); err != nil {
			t.Fatalf("create #%d: %v", i+1, err)
		}
	}

	_, err := s.CreateAlias(ctx, "jean@exemple.com", "jean@exemple.com", "exemple.com")
	if !errors.Is(err, core.ErrRateLimited) {
		t.Errorf("err = %v, want ErrRateLimited", err)
	}
	if n := countAliases(t, pool); n != 2 {
		t.Errorf("rate-limited attempt must not insert; count = %d, want 2", n)
	}
}

func TestIntegrationRateLimitGlobalBackstop(t *testing.T) {
	s, _ := newTestStore(t, func(c *config.Config) {
		c.RateLimits.Global.Hour = 1 // one creation globally, any sender
	})
	ctx := context.Background()

	if _, err := s.CreateAlias(ctx, "a@exemple.com", "a@exemple.com", "exemple.com"); err != nil {
		t.Fatalf("first create (user a): %v", err)
	}
	_, err := s.CreateAlias(ctx, "b@exemple.com", "b@exemple.com", "exemple.com")
	if !errors.Is(err, core.ErrRateLimited) {
		t.Errorf("second create (user b) err = %v, want ErrRateLimited (global backstop)", err)
	}
}

func TestIntegrationDeactivateAlias(t *testing.T) {
	s, pool := newTestStore(t, nil)
	ctx := context.Background()

	owner := "jean@exemple.com"
	alias, err := s.CreateAlias(ctx, owner, owner, "exemple.com")
	if err != nil {
		t.Fatalf("CreateAlias: %v", err)
	}

	// Not found.
	if st, err := s.DeactivateAlias(ctx, "inconnu@exemple.com", owner); err != nil || st != core.DeactivateNotFound {
		t.Errorf("not found: got (%v, %v), want (%v, nil)", st, err, core.DeactivateNotFound)
	}

	// Not owned.
	if st, err := s.DeactivateAlias(ctx, alias, "pierre@exemple.com"); err != nil || st != core.DeactivateNotOwned {
		t.Errorf("not owned: got (%v, %v), want (%v, nil)", st, err, core.DeactivateNotOwned)
	}

	// Success.
	if st, err := s.DeactivateAlias(ctx, alias, owner); err != nil || st != core.DeactivateDone {
		t.Fatalf("deactivate: got (%v, %v), want (%v, nil)", st, err, core.DeactivateDone)
	}

	// The row is now inactive (so Postfix's active=TRUE lookup would skip it).
	var active bool
	if err := pool.QueryRow(ctx, `SELECT active FROM aliases WHERE alias = $1`, alias).Scan(&active); err != nil {
		t.Fatalf("read back: %v", err)
	}
	if active {
		t.Error("alias should be inactive after deactivate")
	}

	// Already inactive.
	if st, err := s.DeactivateAlias(ctx, alias, owner); err != nil || st != core.DeactivateAlreadyInactive {
		t.Errorf("already inactive: got (%v, %v), want (%v, nil)", st, err, core.DeactivateAlreadyInactive)
	}
}

func TestIntegrationListAliases(t *testing.T) {
	s, pool := newTestStore(t, nil)
	ctx := context.Background()

	owner := "jean@exemple.com"
	if list, total, err := s.ListAliases(ctx, owner, 10); err != nil || total != 0 || len(list) != 0 {
		t.Fatalf("empty: got (%v, %d, %v), want ([], 0, nil)", list, total, err)
	}

	// Three aliases for owner, with distinct creation dates, one inactive, and
	// one alias belonging to someone else that must never be listed.
	const ins = `INSERT INTO aliases (alias, destination, domain, created_by, created_at, active)
	             VALUES ($1, $2, 'exemple.com', $2, now() - $3::interval, $4)`
	for _, r := range []struct {
		alias, owner, age string
		active            bool
	}{
		{"vieux@exemple.com", owner, "3 days", false},
		{"moyen@exemple.com", owner, "2 days", true},
		{"recent@exemple.com", owner, "1 day", true},
		{"autre@exemple.com", "pierre@exemple.com", "1 hour", true},
	} {
		if _, err := pool.Exec(ctx, ins, r.alias, r.owner, r.age, r.active); err != nil {
			t.Fatalf("insert %s: %v", r.alias, err)
		}
	}

	list, total, err := s.ListAliases(ctx, owner, 10)
	if err != nil {
		t.Fatalf("ListAliases: %v", err)
	}
	if total != 3 || len(list) != 3 {
		t.Fatalf("got %d rows, total %d, want 3 and 3: %+v", len(list), total, list)
	}
	want := []string{"recent@exemple.com", "moyen@exemple.com", "vieux@exemple.com"}
	for i, a := range list {
		if a.Alias != want[i] {
			t.Errorf("row %d = %q, want %q (newest first)", i, a.Alias, want[i])
		}
		if a.CreatedAt.IsZero() {
			t.Errorf("row %d: zero created_at", i)
		}
	}
	if list[2].Active || !list[0].Active {
		t.Errorf("active flags wrong: %+v", list)
	}

	// The limit bounds the rows but not the reported total.
	list, total, err = s.ListAliases(ctx, owner, 2)
	if err != nil || total != 3 || len(list) != 2 || list[0].Alias != "recent@exemple.com" {
		t.Errorf("limited: got (%+v, %d, %v), want 2 newest rows and total 3", list, total, err)
	}
}

func TestIntegrationLogAudit(t *testing.T) {
	s, pool := newTestStore(t, nil)
	ctx := context.Background()

	err := s.LogAudit(ctx, core.AuditEntry{
		SASLUser: "jean@exemple.com",
		Outcome:  core.OutcomeCreated,
		Alias:    "a1b2c3d4@exemple.com",
	})
	if err != nil {
		t.Fatalf("LogAudit: %v", err)
	}

	var outcome, alias string
	err = pool.QueryRow(ctx,
		`SELECT outcome, alias FROM audit_log ORDER BY id DESC LIMIT 1`).Scan(&outcome, &alias)
	if err != nil {
		t.Fatalf("read audit row: %v", err)
	}
	if outcome != string(core.OutcomeCreated) || alias != "a1b2c3d4@exemple.com" {
		t.Errorf("audit row = outcome %q / alias %q", outcome, alias)
	}
}

// TestIntegrationFromHeaderBounded verifies the 0002 CHECK backstop: the
// database refuses an over-long from_header even if application-level clamping
// were bypassed (CWE-770).
func TestIntegrationFromHeaderBounded(t *testing.T) {
	_, pool := newTestStore(t, nil)
	ctx := context.Background()

	oversized := strings.Repeat("a", 257)
	_, err := pool.Exec(ctx,
		`INSERT INTO audit_log (from_header, outcome) VALUES ($1, $2)`,
		oversized, string(core.OutcomeRejectedUnauth))
	if err == nil {
		t.Fatal("oversized from_header was accepted; CHECK constraint missing")
	}

	// A value at the cap must still be accepted.
	atCap := strings.Repeat("a", 256)
	if _, err := pool.Exec(ctx,
		`INSERT INTO audit_log (from_header, outcome) VALUES ($1, $2)`,
		atCap, string(core.OutcomeRejectedUnauth)); err != nil {
		t.Fatalf("value at the cap was rejected: %v", err)
	}
}

func countAudit(t *testing.T, pool *pgxpool.Pool, where string, args ...any) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(context.Background(), `SELECT count(*) FROM audit_log WHERE `+where, args...).Scan(&n); err != nil {
		t.Fatalf("count audit rows: %v", err)
	}
	return n
}

// TestIntegrationLogAuditUnauthenticatedQuota verifies the hourly cap on
// unauthenticated audit rows (CWE-770): limit normal rows, then one marker
// row, then nothing; other outcomes are never capped.
func TestIntegrationLogAuditUnauthenticatedQuota(t *testing.T) {
	const limit = 3
	s, pool := newTestStore(t, func(c *config.Config) { c.Audit.MaxUnauthenticatedPerHour = limit })
	ctx := context.Background()

	for i := 0; i < limit+5; i++ {
		if err := s.LogAudit(ctx, core.AuditEntry{FromHeader: "spam@evil.test", Outcome: core.OutcomeRejectedUnauth, Detail: "no SASL identity"}); err != nil {
			t.Fatalf("LogAudit #%d: %v", i, err)
		}
	}
	unauth := string(core.OutcomeRejectedUnauth)
	if n := countAudit(t, pool, `outcome = $1`, unauth); n != limit+1 {
		t.Errorf("unauthenticated rows = %d, want %d (limit + marker)", n, limit+1)
	}
	if n := countAudit(t, pool, `outcome = $1 AND detail = $2`, unauth, AuditQuotaMarker); n != 1 {
		t.Errorf("marker rows = %d, want 1", n)
	}

	// Rows older than an hour no longer count: the window slides.
	if _, err := pool.Exec(ctx, `UPDATE audit_log SET at = now() - interval '2 hours'`); err != nil {
		t.Fatal(err)
	}
	if err := s.LogAudit(ctx, core.AuditEntry{Outcome: core.OutcomeRejectedUnauth, Detail: "no SASL identity"}); err != nil {
		t.Fatal(err)
	}
	if n := countAudit(t, pool, `outcome = $1 AND detail = 'no SASL identity' AND at > now() - interval '1 hour'`, unauth); n != 1 {
		t.Errorf("rows after the window slid = %d, want 1", n)
	}

	// Authenticated outcomes are not capped.
	for i := 0; i < limit+2; i++ {
		if err := s.LogAudit(ctx, core.AuditEntry{SASLUser: "jean@exemple.com", Outcome: core.OutcomeRejectedUnauthorized}); err != nil {
			t.Fatal(err)
		}
	}
	if n := countAudit(t, pool, `outcome = $1`, string(core.OutcomeRejectedUnauthorized)); n != limit+2 {
		t.Errorf("unauthorized rows = %d, want %d (not capped)", n, limit+2)
	}
}

func TestIntegrationLogAuditUnauthenticatedUnlimited(t *testing.T) {
	s, pool := newTestStore(t, func(c *config.Config) { c.Audit.MaxUnauthenticatedPerHour = -1 })
	ctx := context.Background()
	for i := 0; i < 10; i++ {
		if err := s.LogAudit(ctx, core.AuditEntry{Outcome: core.OutcomeRejectedUnauth}); err != nil {
			t.Fatal(err)
		}
	}
	if n := countAudit(t, pool, `outcome = $1`, string(core.OutcomeRejectedUnauth)); n != 10 {
		t.Errorf("rows = %d, want 10 (unlimited)", n)
	}
}

// TestIntegrationPurgeAudit verifies both retention periods and that a
// negative period keeps rows forever.
func TestIntegrationPurgeAudit(t *testing.T) {
	seed := func(t *testing.T, pool *pgxpool.Pool) {
		t.Helper()
		_, err := pool.Exec(context.Background(), `
			INSERT INTO audit_log (at, outcome, detail) VALUES
			  (now() - interval '400 days', 'created',                  'old-auth'),
			  (now() - interval '100 days', 'created',                  'mid-auth'),
			  (now() - interval '100 days', 'rejected_unauthenticated', 'mid-unauth'),
			  (now() - interval '1 day',    'rejected_unauthenticated', 'new-unauth'),
			  (now(),                       'created',                  'new-auth')`)
		if err != nil {
			t.Fatalf("seed: %v", err)
		}
	}
	remaining := func(t *testing.T, pool *pgxpool.Pool) string {
		t.Helper()
		var got string
		if err := pool.QueryRow(context.Background(),
			`SELECT coalesce(string_agg(detail, ',' ORDER BY detail), '') FROM audit_log`).Scan(&got); err != nil {
			t.Fatal(err)
		}
		return got
	}

	cases := []struct {
		name         string
		days, unauth int
		wantDeleted  int64
		wantLeft     string
	}{
		{"both bounds", 365, 30, 2, "mid-auth,new-auth,new-unauth"},
		{"keep forever", -1, -1, 0, "mid-auth,mid-unauth,new-auth,new-unauth,old-auth"},
		{"only unauthenticated", -1, 30, 1, "mid-auth,new-auth,new-unauth,old-auth"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, pool := newTestStore(t, func(c *config.Config) {
				c.Audit.RetentionDays = tc.days
				c.Audit.UnauthenticatedRetentionDays = tc.unauth
			})
			seed(t, pool)
			n, err := s.PurgeAudit(context.Background())
			if err != nil {
				t.Fatalf("PurgeAudit: %v", err)
			}
			if n != tc.wantDeleted {
				t.Errorf("deleted = %d, want %d", n, tc.wantDeleted)
			}
			if got := remaining(t, pool); got != tc.wantLeft {
				t.Errorf("remaining = %q, want %q", got, tc.wantLeft)
			}
		})
	}
}

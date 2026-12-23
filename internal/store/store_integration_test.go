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

// Package store is the PostgreSQL-backed persistence layer. It is the only
// package that imports the database driver. All queries are parameterized;
// no value from the incoming mail is ever concatenated into SQL.
package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/rodo/postautoalias/internal/alias"
	"github.com/rodo/postautoalias/internal/config"
	"github.com/rodo/postautoalias/internal/core"
	"github.com/rodo/postautoalias/internal/ratelimit"
	"github.com/rodo/postautoalias/internal/trace"
	"github.com/rodo/postautoalias/internal/wordlist"
)

// uniqueViolation is the PostgreSQL SQLSTATE for a unique constraint violation.
const uniqueViolation = "23505"

// globalRateLockKey keys the advisory lock that serializes the global-quota
// check across senders. It is an arbitrary constant chosen above 2^31 so it can
// never collide with an int4 hashtext() value used for the per-sender locks.
const globalRateLockKey int64 = 0x706175746F616C // "pautoal"

// Store wraps a connection pool and the configuration.
type Store struct {
	pool  *pgxpool.Pool
	cfg   *config.Config
	trace trace.Func
}

// New builds a Store.
func New(pool *pgxpool.Pool, cfg *config.Config) *Store {
	return &Store{pool: pool, cfg: cfg}
}

// SetTrace enables step-by-step debug output (--verbose).
func (s *Store) SetTrace(t trace.Func) { s.trace = t }

// IsAllowed reports whether user is an active authorized sender.
func (s *Store) IsAllowed(ctx context.Context, user string) (bool, error) {
	const q = `SELECT 1 FROM allowed_senders WHERE address = $1 AND active = TRUE`
	var one int
	switch err := s.pool.QueryRow(ctx, q, user).Scan(&one); {
	case errors.Is(err, pgx.ErrNoRows):
		return false, nil
	case err != nil:
		return false, fmt.Errorf("store: is-allowed: %w", err)
	}
	return true, nil
}

// AuditQuotaMarker is the detail of the one audit_log row written when the
// hourly quota of unauthenticated attempts is reached. Further attempts in that
// hour are not stored; they remain in the mail log (syslog).
const AuditQuotaMarker = "audit quota reached: further unauthenticated attempts logged to syslog only"

// LogAudit appends one row to audit_log on a best-effort basis.
//
// Unauthenticated attempts can be sent by anyone reaching the trigger address,
// so their rows are capped at audit.max_unauthenticated_per_hour per rolling
// hour (CWE-770). The check and the insert are a single statement: the first
// attempt past the cap is stored with AuditQuotaMarker as detail, the next
// ones are dropped. Concurrent deliveries may overshoot by a few rows, bounded
// by Postfix's delivery concurrency. Other outcomes require a SASL identity
// and are always stored.
func (s *Store) LogAudit(ctx context.Context, e core.AuditEntry) error {
	limit := s.cfg.Audit.MaxUnauthenticatedPerHour
	if e.Outcome != core.OutcomeRejectedUnauth || limit <= 0 {
		const q = `INSERT INTO audit_log (sasl_user, from_header, outcome, alias, detail)
		           VALUES ($1, $2, $3, $4, $5)`
		_, err := s.pool.Exec(ctx, q,
			nullable(e.SASLUser), nullable(e.FromHeader), string(e.Outcome),
			nullable(e.Alias), nullable(e.Detail))
		if err != nil {
			return fmt.Errorf("store: log-audit: %w", err)
		}
		return nil
	}

	// The inner LIMIT bounds the count scan to limit+1 rows, whatever the
	// volume of the attack. n < limit: normal row; n = limit: marker row;
	// n > limit: nothing.
	const q = `WITH recent AS (
	               SELECT count(*) AS n FROM (
	                   SELECT 1 FROM audit_log
	                    WHERE outcome = $3 AND at > now() - interval '1 hour'
	                    LIMIT $6 + 1) r)
	           INSERT INTO audit_log (sasl_user, from_header, outcome, alias, detail)
	           SELECT $1, $2, $3, $4, CASE WHEN n < $6 THEN $5 ELSE $7 END
	             FROM recent WHERE n <= $6`
	tag, err := s.pool.Exec(ctx, q,
		nullable(e.SASLUser), nullable(e.FromHeader), string(e.Outcome),
		nullable(e.Alias), nullable(e.Detail), limit, AuditQuotaMarker)
	if err != nil {
		return fmt.Errorf("store: log-audit: %w", err)
	}
	if tag.RowsAffected() == 0 {
		s.trace.Printf("audit: unauthenticated quota (%d/h) reached, row not stored", limit)
	}
	return nil
}

// PurgeAudit deletes the audit_log rows older than audit.retention_days, and
// the unauthenticated-attempt rows older than
// audit.unauthenticated_retention_days. A negative setting keeps those rows
// forever. It returns the number of rows deleted.
func (s *Store) PurgeAudit(ctx context.Context) (int64, error) {
	const q = `DELETE FROM audit_log
	            WHERE ($1::int > 0 AND at < now() - make_interval(days => $1::int))
	               OR ($2::int > 0 AND outcome = $3
	                   AND at < now() - make_interval(days => $2::int))`
	tag, err := s.pool.Exec(ctx, q,
		s.cfg.Audit.RetentionDays, s.cfg.Audit.UnauthenticatedRetentionDays,
		string(core.OutcomeRejectedUnauth))
	if err != nil {
		return 0, fmt.Errorf("store: purge-audit: %w", err)
	}
	return tag.RowsAffected(), nil
}

// CreateAlias enforces the rate limits and inserts a new alias inside a single
// transaction. Advisory locks serialize concurrent creations so the limits
// cannot be bypassed by racing requests: a per-sender lock guards the per-sender
// quota, and a constant-key lock guards the instance-wide global quota whenever
// one is configured. On a unique-constraint collision the local-part is
// regenerated up to MaxAttempts times.
func (s *Store) CreateAlias(ctx context.Context, createdBy, destination, domain string) (string, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return "", fmt.Errorf("store: begin: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after a successful commit

	// When a global limit is configured, serialize every creation on a single
	// constant-key lock: the global usage read below is instance-wide, so a
	// per-sender lock alone would let concurrent distinct senders all observe
	// the same remaining global quota and overrun it. This lock is taken first
	// to keep a total lock ordering (global before per-sender), which rules out
	// deadlocks between the two.
	if s.cfg.RateLimits.Global.Active() {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, globalRateLockKey); err != nil {
			return "", fmt.Errorf("store: global lock: %w", err)
		}
		s.trace.Printf("store: global creation lock acquired")
	}

	// Serialize concurrent creations for this sender.
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, createdBy); err != nil {
		return "", fmt.Errorf("store: lock: %w", err)
	}
	s.trace.Printf("store: per-sender lock acquired for %q", createdBy)

	usage, err := s.usage(ctx, tx, createdBy)
	if err != nil {
		return "", err
	}
	policy := ratelimit.Policy{PerSender: s.cfg.RateLimits.PerSender, Global: s.cfg.RateLimits.Global}
	s.trace.Printf("store: usage sender=%+v global=%+v; limits sender=%+v global=%+v",
		usage.PerSender, usage.Global, policy.PerSender, policy.Global)
	if d := ratelimit.Check(usage, policy); !d.Allowed {
		s.trace.Printf("store: rate limit reached: %s/%s", d.Scope, d.Window)
		return "", fmt.Errorf("%w: %s/%s", core.ErrRateLimited, d.Scope, d.Window)
	}

	const insert = `INSERT INTO aliases (alias, destination, domain, created_by)
	                VALUES ($1, $2, $3, $4)`
	// In word mode, max_attempts readable candidates are tried first, then
	// max_attempts opaque random ones.
	attempts := s.cfg.Alias.MaxAttempts
	if s.cfg.Alias.Mode == config.ModeWord {
		attempts *= 2
	}
	for attempt := 0; attempt < attempts; attempt++ {
		local, err := s.candidate(attempt, createdBy)
		if err != nil {
			return "", fmt.Errorf("store: generate: %w", err)
		}
		full := local + "@" + domain
		s.trace.Printf("store: attempt %d/%d: trying %s", attempt+1, attempts, full)

		// Each attempt runs inside a SAVEPOINT (pgx nested transaction): a
		// unique-constraint violation otherwise aborts the whole transaction
		// (SQLSTATE 25P02) and we could not retry while keeping the advisory
		// lock and the quota check.
		sp, err := tx.Begin(ctx)
		if err != nil {
			return "", fmt.Errorf("store: savepoint: %w", err)
		}
		_, err = sp.Exec(ctx, insert, full, destination, domain, createdBy)
		if err == nil {
			if err := sp.Commit(ctx); err != nil {
				return "", fmt.Errorf("store: release savepoint: %w", err)
			}
			if err := tx.Commit(ctx); err != nil {
				return "", fmt.Errorf("store: commit: %w", err)
			}
			s.trace.Printf("store: inserted and committed %s", full)
			return full, nil
		}
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == uniqueViolation {
			_ = sp.Rollback(ctx) // undo this attempt, keep the outer tx alive
			s.trace.Printf("store: %s already exists (collision), retrying", full)
			continue // collision, try another local-part
		}
		return "", fmt.Errorf("store: insert: %w", err)
	}
	s.trace.Printf("store: all %d attempts collided", attempts)
	return "", core.ErrExhausted
}

// candidate returns the local-part to try at the given attempt. In word mode,
// the first max_attempts candidates are readable (<login>-<word>-<word|NN>);
// after that, or when the login yields no usable prefix, it falls back to the
// opaque random generator.
func (s *Store) candidate(attempt int, createdBy string) (string, error) {
	if s.cfg.Alias.Mode == config.ModeWord && attempt < s.cfg.Alias.MaxAttempts {
		words, err := wordlist.Words()
		if err != nil {
			return "", err
		}
		local, err := alias.Readable(createdBy, words)
		if !errors.Is(err, alias.ErrNoPrefix) {
			return local, err
		}
		s.trace.Printf("store: no usable prefix in %q, using a random alias", createdBy)
	} else if s.cfg.Alias.Mode == config.ModeWord && attempt == s.cfg.Alias.MaxAttempts {
		s.trace.Printf("store: %d readable aliases collided, falling back to random", attempt)
	}
	return alias.Generate(s.cfg.Alias.Length, s.cfg.Alias.Charset)
}

// DeactivateAlias implements the 'destroy' command: it sets active = FALSE for
// an alias owned by owner. The row is locked FOR UPDATE to avoid races. The
// returned status lets the caller craft an explicit message.
func (s *Store) DeactivateAlias(ctx context.Context, alias, owner string) (core.DeactivateStatus, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, fmt.Errorf("store: begin: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after a successful commit

	var createdBy string
	var active bool
	err = tx.QueryRow(ctx,
		`SELECT created_by, active FROM aliases WHERE alias = $1 FOR UPDATE`, alias).
		Scan(&createdBy, &active)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return core.DeactivateNotFound, nil
	case err != nil:
		return 0, fmt.Errorf("store: deactivate lookup: %w", err)
	case createdBy != owner:
		return core.DeactivateNotOwned, nil
	case !active:
		return core.DeactivateAlreadyInactive, nil
	}

	if _, err := tx.Exec(ctx, `UPDATE aliases SET active = FALSE WHERE alias = $1`, alias); err != nil {
		return 0, fmt.Errorf("store: deactivate update: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, fmt.Errorf("store: deactivate commit: %w", err)
	}
	return core.DeactivateDone, nil
}

// ListAliases implements the 'list' command: it returns the aliases created by
// owner, active or not, newest first, at most limit of them, together with the
// total number of aliases owner has. The window count is computed before the
// LIMIT, so a single indexed query (aliases_creator_time_idx) gives both.
func (s *Store) ListAliases(ctx context.Context, owner string, limit int) ([]core.AliasInfo, int, error) {
	const q = `SELECT alias, created_at, active, count(*) OVER ()
	             FROM aliases
	            WHERE created_by = $1
	            ORDER BY created_at DESC, id DESC
	            LIMIT $2`
	rows, err := s.pool.Query(ctx, q, owner, limit)
	if err != nil {
		return nil, 0, fmt.Errorf("store: list: %w", err)
	}
	defer rows.Close()

	var (
		list  []core.AliasInfo
		total int
	)
	for rows.Next() {
		var a core.AliasInfo
		if err := rows.Scan(&a.Alias, &a.CreatedAt, &a.Active, &total); err != nil {
			return nil, 0, fmt.Errorf("store: list scan: %w", err)
		}
		list = append(list, a)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("store: list: %w", err)
	}
	return list, total, nil
}

// usage counts creations over the sliding windows, per-sender and globally.
// Intervals are fixed SQL literals; the only parameter is the sender address.
func (s *Store) usage(ctx context.Context, tx pgx.Tx, user string) (ratelimit.Usage, error) {
	var u ratelimit.Usage
	const perSenderQ = `
	  SELECT
	    count(*) FILTER (WHERE created_at >= now() - interval '1 hour'),
	    count(*) FILTER (WHERE created_at >= now() - interval '1 day'),
	    count(*) FILTER (WHERE created_at >= now() - interval '1 year'),
	    count(*)
	  FROM aliases WHERE created_by = $1`
	if err := tx.QueryRow(ctx, perSenderQ, user).Scan(
		&u.PerSender.Hour, &u.PerSender.Day, &u.PerSender.Year, &u.PerSender.Total); err != nil {
		return u, fmt.Errorf("store: usage per-sender: %w", err)
	}
	const globalQ = `
	  SELECT
	    count(*) FILTER (WHERE created_at >= now() - interval '1 hour'),
	    count(*) FILTER (WHERE created_at >= now() - interval '1 day'),
	    count(*) FILTER (WHERE created_at >= now() - interval '1 year'),
	    count(*)
	  FROM aliases`
	if err := tx.QueryRow(ctx, globalQ).Scan(
		&u.Global.Hour, &u.Global.Day, &u.Global.Year, &u.Global.Total); err != nil {
		return u, fmt.Errorf("store: usage global: %w", err)
	}
	return u, nil
}

// nullable maps an empty string to a SQL NULL.
func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

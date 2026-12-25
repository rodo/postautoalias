// Command postautoalias is the bot invoked by the Postfix pipe transport.
// It reads the trigger message on stdin and the envelope metadata from argv:
//
//	argv = nexthop sender recipient domain sasl_username
//
// and exits with a sysexits.h code so Postfix can distinguish a permanent
// reject from a temporary failure.
package main

import (
	"context"
	"fmt"
	"io"
	"log/syslog"
	"os"
	"runtime"
	"runtime/debug"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/rodo/postautoalias/internal/config"
	"github.com/rodo/postautoalias/internal/exitcode"
	"github.com/rodo/postautoalias/internal/handler"
	"github.com/rodo/postautoalias/internal/mailer"
	"github.com/rodo/postautoalias/internal/store"
	"github.com/rodo/postautoalias/internal/trace"
	"github.com/rodo/postautoalias/internal/wordlist"
)

const (
	defaultConfigPath = "/etc/postautoalias/config.json"
	maxMessageBytes   = 1 << 20 // 1 MiB cap on the trigger message
	requestTimeout    = 15 * time.Second
	purgeTimeout      = 10 * time.Minute
)

// Build information, injected at build time via:
//
//	-ldflags "-X main.version=... -X main.commit=... -X main.date=..."
var (
	version = "dev"
	commit  = "none"
	date    = "unknown"
)

func main() {
	os.Exit(run())
}

// versionString returns the human-readable version line. When the binary was
// built without ldflags (e.g. `go install`), it falls back to the VCS revision
// recorded by the Go toolchain.
func versionString() string {
	c := commit
	if c == "none" {
		if info, ok := debug.ReadBuildInfo(); ok {
			for _, s := range info.Settings {
				if s.Key == "vcs.revision" {
					c = s.Value
					if len(c) > 12 {
						c = c[:12]
					}
				}
			}
		}
	}
	// runtime.Version() is the Go toolchain that actually compiled this binary.
	return fmt.Sprintf("postautoalias %s (commit %s, built %s, %s)", version, c, date, runtime.Version())
}

// configPath returns the config file location: the --config flag if given,
// else $POSTAUTOALIAS_CONFIG, else the default path.
func configPath(flag string) string {
	if flag != "" {
		return flag
	}
	if p := os.Getenv("POSTAUTOALIAS_CONFIG"); p != "" {
		return p
	}
	return defaultConfigPath
}

// options holds the leading flags.
type options struct {
	configPath string // --config PATH ("" when absent)
	verbose    bool   // --verbose: trace every step on stderr
}

// parseFlags strips the leading flags from args: `--config PATH` /
// `--config=PATH` and `--verbose`, in any order, each also accepted with a
// single dash. It returns them and the remaining arguments. Parsing stops at
// the first other argument, so Postfix's positional pipe arguments that follow
// are never parsed as flags.
func parseFlags(args []string) (opts options, rest []string, err error) {
	for len(args) > 0 {
		a := args[0]
		switch {
		case a == "--verbose" || a == "-verbose":
			opts.verbose = true
			args = args[1:]
		case a == "--config" || a == "-config":
			if len(args) < 2 || args[1] == "" {
				return options{}, nil, fmt.Errorf("%s requires a file path", a)
			}
			opts.configPath = args[1]
			args = args[2:]
		case strings.HasPrefix(a, "--config=") || strings.HasPrefix(a, "-config="):
			name, p, _ := strings.Cut(a, "=")
			if p == "" {
				return options{}, nil, fmt.Errorf("%s requires a file path", name)
			}
			opts.configPath = p
			args = args[1:]
		default:
			return opts, args, nil
		}
	}
	return opts, args, nil
}

// check verifies that the config file at path loads and validates, and that
// the configured database is reachable. It reports each step on out (errors on
// errOut) and returns exitcode.Config or exitcode.Unavailable on failure. The
// DSN is never printed, as it may carry a password.
func check(ctx context.Context, path string, out, errOut io.Writer) int {
	cfg, err := config.Load(path)
	if err != nil {
		fmt.Fprintln(errOut, "postautoalias: check:", err)
		return exitcode.Config
	}
	fmt.Fprintf(out, "config: OK (%s)\n", path)

	if cfg.Alias.Mode == config.ModeWord {
		words, err := wordlist.Words()
		if err != nil {
			fmt.Fprintln(errOut, "postautoalias: check:", err)
			return exitcode.Config
		}
		fmt.Fprintf(out, "wordlist: OK (%d words)\n", len(words))
	}

	pool, err := pgxpool.New(ctx, cfg.Database.DSN)
	if err != nil {
		fmt.Fprintln(errOut, "postautoalias: check: db:", err)
		return exitcode.Config // the DSN itself is malformed
	}
	defer pool.Close()
	if err := pool.Ping(ctx); err != nil {
		fmt.Fprintln(errOut, "postautoalias: check: db:", err)
		return exitcode.Unavailable
	}
	fmt.Fprintln(out, "database: OK")
	return exitcode.OK
}

// purgeAudit applies the audit_log retention (audit.retention_days and
// audit.unauthenticated_retention_days) and reports the number of rows
// deleted. Meant to be run periodically (systemd timer or cron), not by
// Postfix. The DSN is never printed.
func purgeAudit(ctx context.Context, path string, out, errOut io.Writer) int {
	cfg, err := config.Load(path)
	if err != nil {
		fmt.Fprintln(errOut, "postautoalias: purge-audit:", err)
		return exitcode.Config
	}
	pool, err := pgxpool.New(ctx, cfg.Database.DSN)
	if err != nil {
		fmt.Fprintln(errOut, "postautoalias: purge-audit: db:", err)
		return exitcode.Config
	}
	defer pool.Close()
	n, err := store.New(pool, cfg).PurgeAudit(ctx)
	if err != nil {
		fmt.Fprintln(errOut, "postautoalias: purge-audit:", err)
		return exitcode.Unavailable
	}
	fmt.Fprintf(out, "audit: purged %d rows (retention_days=%d, unauthenticated_retention_days=%d)\n",
		n, cfg.Audit.RetentionDays, cfg.Audit.UnauthenticatedRetentionDays)
	return exitcode.OK
}

func run() int {
	// An optional leading --config PATH selects the config file; it may precede
	// --version, --check or the Postfix pipe arguments (e.g. in master.cf).
	opts, args, err := parseFlags(os.Args[1:])
	if err != nil {
		fmt.Fprintln(os.Stderr, "postautoalias:", err)
		return exitcode.Usage
	}
	cfgPath := configPath(opts.configPath)

	// --version, --check and --purge-audit must be checked before anything else. Postfix
	// always invokes the bot with its positional pipe arguments, never with one
	// of these single flags.
	if len(args) == 1 {
		switch args[0] {
		case "-v", "-V", "-version", "--version", "version":
			fmt.Println(versionString())
			return exitcode.OK
		case "-check", "--check", "check":
			ctx, cancel := context.WithTimeout(context.Background(), requestTimeout)
			defer cancel()
			return check(ctx, cfgPath, os.Stdout, os.Stderr)
		case "-purge-audit", "--purge-audit", "purge-audit":
			// A large first purge may take longer than one request.
			ctx, cancel := context.WithTimeout(context.Background(), purgeTimeout)
			defer cancel()
			return purgeAudit(ctx, cfgPath, os.Stdout, os.Stderr)
		}
	}

	var tr trace.Func
	if opts.verbose {
		tr = trace.To(os.Stderr)
		tr.Printf("start: %s", versionString())
	}
	code := serve(cfgPath, args, tr)
	tr.Printf("exit: %d (%s)", code, exitcode.Name(code))
	return code
}

// serve handles one Postfix pipe invocation: args are the positional pipe
// arguments, the message is read on stdin. tr traces every step (nil: off).
func serve(cfgPath string, args []string, tr trace.Func) int {
	tr.Printf("config: loading %s", cfgPath)
	cfg, err := config.Load(cfgPath)
	if err != nil {
		tr.Printf("config: FAILED: %v", err)
		fmt.Fprintln(os.Stderr, "postautoalias:", err)
		return exitcode.Config
	}
	tr.Printf("config: OK, alias.mode=%s managed_domains=%q", cfg.Alias.Mode, cfg.ManagedDomains)

	// Postfix pipe argv: nexthop sender recipient domain sasl_username client_address.
	var in handler.Input
	if len(args) >= 4 {
		in.Domain = args[3]
	}
	if len(args) >= 5 {
		in.SASLUser = args[4]
	}
	if len(args) >= 6 {
		in.ClientAddr = args[5]
	}
	tr.Printf("args: %d positional %q -> domain=%q sasl_username=%q client_address=%q",
		len(args), args, in.Domain, in.SASLUser, in.ClientAddr)

	raw, err := io.ReadAll(io.LimitReader(os.Stdin, maxMessageBytes))
	if err != nil {
		fmt.Fprintln(os.Stderr, "postautoalias: read stdin:", err)
		return exitcode.TempFail
	}
	// Drain anything past the cap. Postfix writes the whole message to the
	// pipe; if we exit without consuming it, Postfix's write fails with EPIPE
	// and it treats the delivery as failed — retrying and recreating the alias,
	// which burns the sender/global creation quota (CWE-400).
	drained, err := io.Copy(io.Discard, os.Stdin)
	if err != nil {
		fmt.Fprintln(os.Stderr, "postautoalias: drain stdin:", err)
		return exitcode.TempFail
	}
	in.Raw = raw
	tr.Printf("stdin: read %d bytes (cap %d), %d bytes past the cap discarded", len(raw), maxMessageBytes, drained)

	ctx, cancel := context.WithTimeout(context.Background(), requestTimeout)
	defer cancel()

	pool, err := pgxpool.New(ctx, cfg.Database.DSN)
	if err != nil {
		tr.Printf("db: invalid DSN: %v", err)
		fmt.Fprintln(os.Stderr, "postautoalias: db:", err)
		return exitcode.TempFail
	}
	defer pool.Close()
	// Never print the DSN: it may carry a password.
	cc := pool.Config().ConnConfig
	tr.Printf("db: pool for %s@%s:%d/%s (connects on first query)", cc.User, cc.Host, cc.Port, cc.Database)

	st := store.New(pool, cfg)
	st.SetTrace(tr)
	h := handler.New(cfg, st, mailer.NewSendmail())
	h.SetTrace(tr)
	// Send operational rejection logs to syslog (mail facility) so they land in
	// the mail log as clean, standalone lines for fail2ban — independent of how
	// Postfix captures the pipe command's stderr. Fall back to stderr on failure.
	if sl, err := syslog.New(syslog.LOG_MAIL|syslog.LOG_WARNING, "postautoalias"); err == nil {
		h.SetLogWriter(sl)
		defer sl.Close()
	}
	return h.Handle(ctx, in)
}

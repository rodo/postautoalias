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
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/rodo/postautoalias/internal/config"
	"github.com/rodo/postautoalias/internal/exitcode"
	"github.com/rodo/postautoalias/internal/handler"
	"github.com/rodo/postautoalias/internal/mailer"
	"github.com/rodo/postautoalias/internal/store"
)

const (
	defaultConfigPath = "/etc/postautoalias/config.json"
	maxMessageBytes   = 1 << 20 // 1 MiB cap on the trigger message
	requestTimeout    = 15 * time.Second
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

// configPath returns the config file location: $POSTAUTOALIAS_CONFIG, or the
// default path.
func configPath() string {
	if p := os.Getenv("POSTAUTOALIAS_CONFIG"); p != "" {
		return p
	}
	return defaultConfigPath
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

func run() int {
	// --version and --check are the only flags; they must be checked before
	// anything else. Postfix always invokes the bot with its positional pipe
	// arguments, never with one of these single flags.
	if len(os.Args) == 2 {
		switch os.Args[1] {
		case "-v", "-V", "-version", "--version", "version":
			fmt.Println(versionString())
			return exitcode.OK
		case "-check", "--check", "check":
			ctx, cancel := context.WithTimeout(context.Background(), requestTimeout)
			defer cancel()
			return check(ctx, configPath(), os.Stdout, os.Stderr)
		}
	}

	cfg, err := config.Load(configPath())
	if err != nil {
		fmt.Fprintln(os.Stderr, "postautoalias:", err)
		return exitcode.Config
	}

	// Postfix pipe argv: nexthop sender recipient domain sasl_username client_address.
	args := os.Args[1:]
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

	raw, err := io.ReadAll(io.LimitReader(os.Stdin, maxMessageBytes))
	if err != nil {
		fmt.Fprintln(os.Stderr, "postautoalias: read stdin:", err)
		return exitcode.TempFail
	}
	// Drain anything past the cap. Postfix writes the whole message to the
	// pipe; if we exit without consuming it, Postfix's write fails with EPIPE
	// and it treats the delivery as failed — retrying and recreating the alias,
	// which burns the sender/global creation quota (CWE-400).
	if _, err := io.Copy(io.Discard, os.Stdin); err != nil {
		fmt.Fprintln(os.Stderr, "postautoalias: drain stdin:", err)
		return exitcode.TempFail
	}
	in.Raw = raw

	ctx, cancel := context.WithTimeout(context.Background(), requestTimeout)
	defer cancel()

	pool, err := pgxpool.New(ctx, cfg.Database.DSN)
	if err != nil {
		fmt.Fprintln(os.Stderr, "postautoalias: db:", err)
		return exitcode.TempFail
	}
	defer pool.Close()

	h := handler.New(cfg, store.New(pool, cfg), mailer.NewSendmail())
	// Send operational rejection logs to syslog (mail facility) so they land in
	// the mail log as clean, standalone lines for fail2ban — independent of how
	// Postfix captures the pipe command's stderr. Fall back to stderr on failure.
	if sl, err := syslog.New(syslog.LOG_MAIL|syslog.LOG_WARNING, "postautoalias"); err == nil {
		h.SetLogWriter(sl)
		defer sl.Close()
	}
	return h.Handle(ctx, in)
}

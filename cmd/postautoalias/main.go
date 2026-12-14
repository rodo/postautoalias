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
	"os"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/rquiedeville/postautoalias/internal/config"
	"github.com/rquiedeville/postautoalias/internal/exitcode"
	"github.com/rquiedeville/postautoalias/internal/handler"
	"github.com/rquiedeville/postautoalias/internal/mailer"
	"github.com/rquiedeville/postautoalias/internal/store"
)

const (
	defaultConfigPath = "/etc/postautoalias/config.json"
	maxMessageBytes   = 1 << 20 // 1 MiB cap on the trigger message
	requestTimeout    = 15 * time.Second
)

func main() {
	os.Exit(run())
}

func run() int {
	configPath := os.Getenv("POSTAUTOALIAS_CONFIG")
	if configPath == "" {
		configPath = defaultConfigPath
	}
	cfg, err := config.Load(configPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "postautoalias:", err)
		return exitcode.Config
	}

	// Postfix pipe argv: nexthop sender recipient domain sasl_username.
	args := os.Args[1:]
	var in handler.Input
	if len(args) >= 4 {
		in.Domain = args[3]
	}
	if len(args) >= 5 {
		in.SASLUser = args[4]
	}

	raw, err := io.ReadAll(io.LimitReader(os.Stdin, maxMessageBytes))
	if err != nil {
		fmt.Fprintln(os.Stderr, "postautoalias: read stdin:", err)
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
	return h.Handle(ctx, in)
}

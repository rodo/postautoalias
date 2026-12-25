# postautoalias

Postfix bot for managing aliases by mail. An **authenticated (SASL)** and **authorized**
sender emails a trigger address; the **command is read from the subject** and the bot
replies by mail.

- Full specifications: [`SPECIFICATIONS.md`](SPECIFICATIONS.md)
- Installation guide (PostgreSQL + Postfix, step by step): [`docs/INSTALLATION.md`](docs/INSTALLATION.md)
  (French version: [`docs/INSTALLATION_fr.md`](docs/INSTALLATION_fr.md))

## Identification

Package URL ([purl](https://github.com/package-url/purl-spec)), for SBOMs and
vulnerability scanners:

```
pkg:golang/github.com/rodo/postautoalias
```

Add the release tag for a given version, e.g. `pkg:golang/github.com/rodo/postautoalias@v1.3.1`.
The project has no CPE name in the NVD dictionary.

## Commands (in the mail subject)

| Subject | Effect | Reply |
|---|---|---|
| `new` | creates a unique random alias redirected to the sender | confirmation mail with the alias |
| `destroy <alias>` | disables one of **your** aliases (e.g. `destroy a1b2c3d4@example.com`) | confirmation mail |
| `list` | lists **your** aliases (active and inactive), newest first | mail with each alias, its creation date and state |
| *(other / empty)* | — | help mail listing the commands |

A mail is **never** sent to an unauthenticated or unauthorized sender (silence).
Mails (confirmation, help, explicit error) go only to authorized senders.

## Principles

- **Go**, static binary, a single external dependency (the PostgreSQL driver `pgx`).
- **Parameterized SQL queries only** — no mail data is ever concatenated.
- Trusted identity = **SASL user**, never the `From` header (anti-spoofing).
- **Anti-abuse / anti-DDoS limits** per sender and global (hour/day/year/total),
  applied atomically (advisory lock + counting + insertion in a single transaction).

## Layout

```
cmd/postautoalias/      entry point (invoked by the Postfix pipe transport)
internal/
  alias/                CSPRNG alias generation
  config/               loading/validation of the JSON config
  core/                 shared types and errors (no dependency)
  exitcode/             sysexits.h codes (bounce vs retry)
  handler/              orchestration (testable via interfaces)
  mailer/               sending via local sendmail
  mailmsg/              mail parsing + building the confirmation
  store/                PostgreSQL layer (pgx) — the only one importing the driver
migrations/             SQL schema
```

## Getting started

```bash
# dependencies + build
go mod download
make build                       # or: make build WORDS=my-words.txt (list for alias.mode "word")
./bin/postautoalias --version    # postautoalias v1.1.0 (commit abc1234, built ..., go1.27.5)

# database
createdb postautoalias
psql "postgres:///postautoalias" -f migrations/0001_init.sql

# authorize a sender
psql "postgres:///postautoalias" \
  -c "INSERT INTO allowed_senders (address) VALUES ('john@example.com');"

# configuration
cp config.example.json /etc/postautoalias/config.json   # then edit
./bin/postautoalias --check    # config loads + database reachable (exit 0, 78 or 69)
```

The bot reads its config from the file given by a leading `--config PATH`
(or `--config=PATH`), else `POSTAUTOALIAS_CONFIG`, else
`/etc/postautoalias/config.json`:

```bash
./bin/postautoalias --config ./config.json --check
```

For debugging, a leading `--verbose` prints every processing step on stderr
(see `docs/INSTALLATION.md` §8).

## Tests

```bash
make test          # go test -race ./...
```

The unit tests cover alias generation, rate-limiting logic, config loading, mail
parsing/rendering and handler orchestration (via fakes, without a database or mail
server).

### PostgreSQL integration tests

The `store` layer is covered by integration tests gated by the `integration` build
tag. They apply the migration, then verify against a real database: authorization,
alias creation, uniqueness/collision (`ErrExhausted`), per-sender and global limits
(`ErrRateLimited`), and the audit log. Without `POSTAUTOALIAS_TEST_DSN` they are simply
skipped.

```bash
# disposable database (tables are TRUNCATEd between each test)
export POSTAUTOALIAS_TEST_DSN='postgres://user:pass@localhost:5432/db?sslmode=disable'
go test -tags=integration -race ./internal/store/...
```

Both suites run in CI (GitHub Actions, `.github/workflows/ci.yml`): a `test` job (unit +
gofmt + vet + build) and an `integration` job with a PostgreSQL service.

## Postfix integration

See `SPECIFICATIONS.md` §5. In short:

- `virtual_alias_maps = pgsql:/etc/postfix/pgsql-aliases.cf` (reading the aliases);
- a `pipe` transport in `master.cf` that invokes `bin/postautoalias` with
  `${nexthop} ${sender} ${recipient} ${domain} ${sasl_username}`;
- routing of the trigger address to that transport.

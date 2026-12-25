# Installation

Installation guide for **postautoalias** on a Postfix + PostgreSQL server.

> 🇫🇷 Une version française de ce guide est disponible : [`INSTALLATION_fr.md`](INSTALLATION_fr.md).

The bot is **not a service**: there is no long-running process. Postfix executes it
on demand, once per mail received on the trigger address, via a `pipe` transport. It
reads the message from its standard input, creates the alias, then exits with a
`sysexits.h` exit code that tells Postfix what to do (deliver / reject / retry).

Throughout this guide the example domain is `example.com`: replace it with your own.

---

## 1. Prerequisites

- An already-working **Postfix** server, **authoritative** for the alias domain(s)
  (here `example.com`), with **SASL support on the submission port (587)**: senders
  must authenticate to create an alias.
- **PostgreSQL** ≥ 12, reachable from the mail server (preferably local).
- **Go** ≥ 1.26 to compile (on the build machine; the resulting binary is static and
  needs no runtime dependency). Use a **supported** version (1.26 or 1.27): older
  versions no longer receive security fixes and would embed a vulnerable stdlib into
  the binary.
- The Postfix `pgsql` module (`postfix-pgsql` package on Debian/Ubuntu).

```bash
sudo apt-get install postfix-pgsql    # Debian/Ubuntu
```

---

## 2. Get the binary

Two options.

### Option A — pre-built binary (recommended)

Every `vX.Y.Z` tag publishes **static** binaries built in CI with a recent, supported
Go (hence without the stdlib vulnerabilities an overly old local Go would embed).
Download the archive matching your architecture from the
[Releases](https://github.com/rodo/postautoalias/releases) page:

```bash
VERSION=v1.0.0
curl -sSL -o postautoalias \
  "https://github.com/rodo/postautoalias/releases/download/${VERSION}/postautoalias_${VERSION}_linux_amd64"
# verify integrity
curl -sSL -o checksums.txt \
  "https://github.com/rodo/postautoalias/releases/download/${VERSION}/checksums.txt"
sha256sum --ignore-missing -c checksums.txt
chmod +x postautoalias && ./postautoalias --version
```

### Option B — build it yourself

```bash
git clone https://github.com/rodo/postautoalias.git
cd postautoalias
go mod download
make build            # produces bin/postautoalias (static, CGO disabled)
```

Verify:

```bash
file bin/postautoalias            # ... statically linked
./bin/postautoalias --version     # postautoalias <version> (commit ..., built ..., go1.27.5)
```

> The version is injected at build time (`git describe`). `make build VERSION=1.2.3`
> lets you force it. Handy to trace what is deployed:
> `/opt/postautoalias/bin/postautoalias --version`.

---

## 3. PostgreSQL database

### 3.1 Roles and database

We separate two identities (least privilege):

- `postautoalias` — used by the **bot** (read + insert);
- `postfix_lookup` — used by **Postfix** to resolve aliases (read-only).

```bash
sudo -u postgres psql <<'SQL'
CREATE ROLE postautoalias  LOGIN PASSWORD 'CHANGE_ME_BOT';
CREATE ROLE postfix_lookup LOGIN PASSWORD 'CHANGE_ME_LOOKUP';
CREATE DATABASE postautoalias OWNER postautoalias;
GRANT CONNECT ON DATABASE postautoalias TO postfix_lookup;
SQL
```

### 3.2 Schema

The migration creates the tables and indexes. Apply it as the **owner** of the
database (`postautoalias`):

```bash
psql "postgres://postautoalias:CHANGE_ME_BOT@127.0.0.1/postautoalias" \
     -f migrations/0001_init.sql
```

### 3.3 Read grants for Postfix

Postfix only needs to **read** the `aliases` table:

```bash
sudo -u postgres psql -d postautoalias <<'SQL'
GRANT USAGE  ON SCHEMA public       TO postfix_lookup;
GRANT SELECT ON aliases             TO postfix_lookup;
SQL
```

> The `postautoalias` role owns the tables: it already has all required privileges
> (SELECT on `aliases`/`allowed_senders`, INSERT on `aliases`/`audit_log`, and UPDATE
> on `aliases` for the `destroy` command, which sets `active = FALSE`). Handling a
> mail never runs a DELETE; only the scheduled `--purge-audit` (§10.2) deletes old
> `audit_log` rows.

---

## 4. Deploy the binary and create the system user

```bash
# dedicated system user, no shell, no login home
sudo useradd --system --no-create-home --shell /usr/sbin/nologin postautoalias

# binary
sudo install -D -o root -g root -m 0755 bin/postautoalias /opt/postautoalias/bin/postautoalias
```

---

## 5. Bot configuration

The bot reads its configuration from **`/etc/postautoalias/config.json`** (default
path). To use another file, put `--config PATH` first on the command line, e.g. in
the `argv` of `master.cf` (§7.2), since the Postfix `pipe` transport does not make it
easy to pass an environment variable:

```
  argv=/opt/postautoalias/bin/postautoalias --config /etc/postautoalias/other.json ${nexthop} ...
```

Precedence: `--config`, then `POSTAUTOALIAS_CONFIG`, then the default path.

```bash
sudo install -d -o root -g postautoalias -m 0750 /etc/postautoalias
sudo install -o root -g postautoalias -m 0640 config.example.json /etc/postautoalias/config.json
sudo nano /etc/postautoalias/config.json
```

Example:

```json
{
  "database": { "dsn": "postgres://postautoalias:CHANGE_ME_BOT@127.0.0.1/postautoalias?sslmode=disable" },
  "alias": { "mode": "random", "length": 8, "charset": "abcdefghijklmnopqrstuvwxyz0123456789", "max_attempts": 5 },
  "mail": {
    "bot_from": "alias-bot@example.com",
    "confirmation_subject": "Your new alias: {alias}"
  },
  "managed_domains": ["example.com"],
  "notify_unauthorized": false,
  "notify_rate_limited": false,
  "rate_limits": {
    "per_sender": { "hour": 3, "day": 10, "year": 300, "total": 500 },
    "global":     { "hour": 10, "day": 50, "year": 2000, "total": 5000 }
  },
  "audit": {
    "max_unauthenticated_per_hour": 1000,
    "retention_days": 365,
    "unauthenticated_retention_days": 30
  }
}
```

> The file contains the database password: permissions `0640`, group `postautoalias`,
> never world-readable.

`alias.mode` selects how aliases are built: `random` (default, opaque, e.g.
`a1b2c3d4@example.com`) or `word` (readable, e.g. `john-apple-radish@example.com` or
`john-apple-42@example.com`, built from the SASL login and an embedded French word
list). In `word` mode, the alias reveals the sender's login; after `max_attempts`
collisions the bot falls back to a random alias. Another word list can be embedded at
build time with `make build WORDS=list.txt` (one word per line, 3–6 letters `a-z`).
See `SPECIFICATIONS.md` §12.1.

`audit` bounds the `audit_log` table (CWE-770). Unauthenticated attempts can be sent
by anyone who reaches the trigger address, so at most `max_unauthenticated_per_hour`
of them are stored per rolling hour: past that, a single marker row
(`detail = "audit quota reached: …"`) records that the cap was hit, and the following
attempts only go to the mail log (still seen by fail2ban, §10.1). `retention_days` and
`unauthenticated_retention_days` are applied by `--purge-audit` (§10.2). Omitted
values take the defaults shown above; a negative value disables the bound (unlimited
rows, or keep forever).

Check that the config loads and that the database is reachable, as the bot's user:

```bash
sudo -u postautoalias /opt/postautoalias/bin/postautoalias --check
# config: OK (/etc/postautoalias/config.json)
# database: OK
```

Exit code `0` when everything is fine, `78` for a config error (missing,
invalid file or malformed DSN), `69` when the database cannot be reached.
The DSN is never printed.

---

## 6. Authorize senders

Only the **SASL** identities listed (and active) in `allowed_senders` can create
aliases.

```bash
psql "postgres://postautoalias:CHANGE_ME_BOT@127.0.0.1/postautoalias" <<'SQL'
INSERT INTO allowed_senders (address, note) VALUES ('john@example.com', 'admin');
SQL
```

To disable one without deleting it:

```sql
UPDATE allowed_senders SET active = FALSE WHERE address = 'john@example.com';
```

---

## 7. Postfix configuration

Three parts: **reading** the aliases (pgsql map), the **transport** to the bot, and
**routing** the trigger address to that transport.

### 7.1 Reading aliases (`virtual_alias_maps`)

Create `/etc/postfix/pgsql-aliases.cf` (read by Postfix, read-only identity):

```ini
hosts    = 127.0.0.1
user     = postfix_lookup
password = CHANGE_ME_LOOKUP
dbname   = postautoalias
query    = SELECT destination FROM aliases WHERE alias = '%s' AND active = TRUE
```

```bash
sudo chown root:postfix /etc/postfix/pgsql-aliases.cf
sudo chmod 0640 /etc/postfix/pgsql-aliases.cf
```

In `main.cf`:

```ini
virtual_alias_maps = pgsql:/etc/postfix/pgsql-aliases.cf
```

> ⚠️ **If you already use virtual aliases** (static or otherwise), do **not** replace
> the existing value: Postfix consults `virtual_alias_maps` maps in order, separated
> by spaces (or commas). **Append** the pgsql map after yours. For example, if you had:
> ```ini
> virtual_alias_maps = hash:/etc/postfix/virtual
> ```
> change it to:
> ```ini
> virtual_alias_maps = hash:/etc/postfix/virtual pgsql:/etc/postfix/pgsql-aliases.cf
> ```
> Check the effective value with `postconf virtual_alias_maps`. Order does not matter
> here: static aliases and those of postautoalias live in disjoint namespaces (random
> local-parts), so there is no collision.

> `%s` is Postfix's placeholder; its pgsql client escapes the looked-up value. This is
> the only query Postfix runs itself.

### 7.2 Transport to the bot (`master.cf`)

Append to the end of `/etc/postfix/master.cf`:

```
postautoalias unix - n n - - pipe
  flags=DRhu user=postautoalias
  argv=/opt/postautoalias/bin/postautoalias ${nexthop} ${sender} ${recipient} ${domain} ${sasl_username} ${client_address}
```

The order of the arguments matters: the bot reads `${domain}` (4th), `${sasl_username}`
(5th) and `${client_address}` (6th). `${sasl_username}` is the **authenticated
identity**: it is the only trusted source (the `From` header is never used for
authorization). `${client_address}` is the remote client IP; it plays no role in
authorization, it is only **logged** on rejections to allow a fail2ban ban (see §10.1).
It is optional: if you omit it, the bot still works but rejection logs will carry
`client=-`.

### 7.3 Route the trigger address

We route only `alias@example.com` to the bot's transport via `transport_maps`.

`main.cf`:

```ini
transport_maps = hash:/etc/postfix/transport
```

`/etc/postfix/transport`:

```
alias@example.com   postautoalias:
```

```bash
sudo postmap /etc/postfix/transport
```

> Important: `alias@example.com` must **not** be an entry in `aliases` (otherwise it
> would be rewritten by `virtual_alias_maps` before reaching the transport). The
> created aliases are plain random local-parts: they do not collide with the trigger
> address.

#### Case of a virtual mailbox domain (`virtual_mailbox_domains`)

If the domain of the trigger address is served as a **virtual mailbox domain** (the
most common case on multi-domain servers: mailcow, iRedMail, manual config…),
`transport_maps` **is not enough**. Postfix validates the recipient at the `RCPT`
stage against `virtual_mailbox_maps`, and since `alias@example.com` is not there, it
rejects *before* routing:

```
<alias@example.com>: Recipient address rejected: User unknown in virtual mailbox table
```

To confirm the domain class:

```bash
postconf virtual_mailbox_domains virtual_alias_domains virtual_mailbox_maps transport_maps
```

You must then **declare the address as a valid recipient**, in addition to routing it.
The stored value only serves to pass `RCPT` validation: since `transport_maps` takes
precedence, delivery goes to the pipe and the "mailbox delivery" never happens.

```bash
# 1. mark the address as a known recipient (dedicated map, added to the existing ones)
echo 'alias@example.com   trigger' | sudo tee /etc/postfix/postautoalias_trigger
sudo postmap /etc/postfix/postautoalias_trigger
```

```ini
# main.cf — APPEND to the existing value, do not replace it
virtual_mailbox_maps = <your_existing_maps> hash:/etc/postfix/postautoalias_trigger
```

```bash
sudo postfix reload
# checks
postmap -q alias@example.com hash:/etc/postfix/postautoalias_trigger   # -> trigger (valid recipient)
postmap -q alias@example.com hash:/etc/postfix/transport               # -> postautoalias: (routing)
```

> Alternative: declaring the address in `virtual_alias_maps` (static) would also make
> it valid, but it would be **rewritten** — you would then have to map it to an address
> itself routed to the pipe. The "dummy" `virtual_mailbox_maps` map above is more
> direct and side-effect free.

### 7.4 Require authentication (submission)

Senders must go through the authenticated **submission port (587)**. Check in
`master.cf` that the `submission` service has:

```
submission inet n - y - - smtpd
  -o smtpd_sasl_auth_enable=yes
  -o smtpd_tls_security_level=encrypt
  -o smtpd_client_restrictions=permit_sasl_authenticated,reject
```

This is what guarantees `${sasl_username}` is set when the mail reaches the bot.

### 7.5 Block the trigger in the clear (anti-backscatter)

`transport_maps` routes the trigger address **globally**: it also applies to the
**public SMTP service (port 25)**, where authentication does not happen. Without a
safeguard, an unauthenticated client can write to `alias@example.com` with a **forged**
envelope (`MAIL FROM`). Postfix **accepts and queues** the message *before* handing it
to the bot; the bot drops it, but at that stage a non-zero rejection would make Postfix
emit a **bounce to the forged address** — *backscatter* sent to third parties
(CWE-406).

Two complementary protections:

1. **The bot** silently drops (exit `0`, no bounce) any message without
   `${sasl_username}`: it can therefore never amplify mail toward a third party. This
   is the internal safety net, but it still lets Postfix queue the message needlessly.

2. **Postfix** must refuse the trigger at the `RCPT` stage for unauthenticated clients,
   so that nothing gets queued. Add a reject map, consulted **after**
   `permit_sasl_authenticated` in the global recipient restrictions:

```bash
echo 'alias@example.com   REJECT trigger accepts authenticated submission only' \
  | sudo tee /etc/postfix/postautoalias_reject_unauth
sudo postmap /etc/postfix/postautoalias_reject_unauth
```

```ini
# main.cf — order matters: permit_sasl_authenticated short-circuits BEFORE the reject
smtpd_recipient_restrictions =
    permit_mynetworks
    permit_sasl_authenticated
    check_recipient_access hash:/etc/postfix/postautoalias_reject_unauth
    reject_unauth_destination
```

> An authenticated (submission) sender is accepted by `permit_sasl_authenticated`
> before reaching the map. On port 25, either auth is not offered or the client does
> not authenticate: it hits the `REJECT`, and the trigger is reachable only via
> authenticated submission. Verify:
>
> ```bash
> postmap -q alias@example.com hash:/etc/postfix/postautoalias_reject_unauth   # -> REJECT ...
> ```

> **Variant — reusable restriction class (and a "strict SASL" option).** Instead of a
> dedicated `REJECT` map, you can name the intent with a *restriction class*, consulted
> **first** in the recipient restrictions:
>
> ```ini
> # main.cf
> smtpd_restriction_classes = require_sasl
> require_sasl = permit_sasl_authenticated, reject
>
> smtpd_recipient_restrictions =
>     check_recipient_access hash:/etc/postfix/postautoalias_trigger_auth
>     permit_mynetworks
>     permit_sasl_authenticated
>     reject_unauth_destination
> ```
>
> ```bash
> echo 'alias@example.com   require_sasl' \
>   | sudo tee /etc/postfix/postautoalias_trigger_auth
> sudo postmap /etc/postfix/postautoalias_trigger_auth
> ```
>
> Placed **first**, the map returns the class only for the trigger; every other address
> falls through to the normal chain. The class then decides: authenticated → accepted,
> otherwise → rejected. Equivalent to the `REJECT` map above, but reusable and explicit.
>
> Note: in this strict form, an **un**authenticated client from `mynetworks` is also
> refused (the global `permit_mynetworks` is short-circuited for the trigger). To keep
> network trust, write `require_sasl = permit_mynetworks, permit_sasl_authenticated,
> reject` instead. Local injections (`sendmail`/`pickup`) do not go through `smtpd` and
> are never affected.

### 7.6 Reload Postfix

```bash
sudo postfix check && sudo systemctl reload postfix
```

---

## 8. End-to-end test

From a mail client **authenticated** as `john@example.com` (authorized in step 6), send
to `alias@example.com` a message with **`new` as the subject** (the command is read from
the subject — see "Commands" below).

Expected result:

1. you receive a confirmation mail "Your new alias: `xxxxxxxx@example.com`";
2. one row in the database:

```sql
SELECT alias, destination, created_by, created_at FROM aliases ORDER BY id DESC LIMIT 1;
SELECT at, outcome, sasl_user, alias FROM audit_log ORDER BY id DESC LIMIT 5;
```

3. the alias works: a mail sent to `xxxxxxxx@example.com` is redirected to
   `john@example.com`.

### Manual test without Postfix

The bot can also be run by hand, feeding it a message on stdin. It only reads two
headers: `Subject` (the command) and `From` (recorded in the audit log only); the body
is ignored. A ready-to-use sample is shipped as [`examples/message.eml`](../examples/message.eml)
(domain `exemple.com`, like `config.example.json`; adapt it to yours):

```
From: John Doe <john@example.com>
To: alias@example.com
Subject: new
Date: Wed, 23 Dec 2026 12:00:00 +0100
Message-ID: <test-0001@example.com>
MIME-Version: 1.0
Content-Type: text/plain; charset=utf-8

The body is ignored by the bot.
```

Run it with the Postfix pipe arguments (the first three are ignored, hence `-`):

```bash
sudo -u postautoalias /opt/postautoalias/bin/postautoalias \
  --config /etc/postautoalias/config.json \
  - - - example.com john@example.com 127.0.0.1 < examples/message.eml
echo $?   # 0 on success
```

`example.com` must be in `managed_domains` and `john@example.com` in `allowed_senders`.

Add `--verbose` (first, before or after `--config`) to print every step on stderr:
parsed message, identity, domain and authorization checks, rate-limit usage, each
alias candidate and collision, mail sending, audit write and the final exit code.
The DSN is never printed. Debugging only: in `master.cf`, Postfix would put this
output in its logs and bounces.

```
[verbose +    0.4ms] config: OK, alias.mode=random managed_domains=["example.com"]
[verbose +    0.8ms] domain: "example.com" is managed
[verbose +    3.1ms] auth: "john@example.com" is allowed
[verbose +    4.0ms] store: attempt 1/5: trying k3v9x2qa@example.com
...
[verbose +   12.6ms] exit: 0 (EX_OK)
```

> This sends a **real mail**: the confirmation (or the help) goes to the SASL identity
> (5th argument) through the local `sendmail`. Use an address you own.

### Commands (in the subject)

| Subject | Effect |
|---|---|
| `new` | creates a random alias redirected to you |
| `destroy a1b2c3d4@example.com` | deactivates one of **your** aliases |
| `list` | mails you the list of **your** aliases with their creation date |
| *(other / empty)* | returns a help mail |

Mails (confirmation, help, error) go only to **authenticated and authorized** senders;
otherwise total silence.

---

## 9. Troubleshooting

Deliveries show up in the Postfix log. **Rejections** (unauthenticated or unauthorized
sender) are additionally logged by the bot via syslog (facility `mail`, tag
`postautoalias`), hence in the same file:

```bash
sudo journalctl -u postfix -f
# or
sudo tail -f /var/log/mail.log
# show only the bot's rejections:
sudo grep -E 'postautoalias\[[0-9]+\]: rejected ' /var/log/mail.log
```

Example rejection lines (used by fail2ban, §10.1):

```
host postautoalias[2451]: rejected unauthorized sender: client=203.0.113.7 sasl="john@example.com" from="john@example.com"
host postautoalias[2460]: rejected unauthenticated sender: client=203.0.113.9 from="attacker@elsewhere.net"
```

The `audit_log` table traces every attempt. Interpreting the exit codes (`outcome`
column):

| Symptom | Likely cause | Lead |
|---|---|---|
| `outcome = rejected_unauthenticated` | `${sasl_username}` empty | The mail did not go through authenticated submission; check §7.4. The bot drops it silently (exit `0`, no bounce); also block it at `RCPT` (§7.5) |
| `outcome = rejected_unauthorized` | identity absent/inactive in `allowed_senders` | Add the address (§6) |
| `outcome = rate_limited` | limit reached | See `rate_limits` (§5) and `audit_log.detail` (`scope/window`) |
| `outcome = error` + temporary reject | database unreachable, unmanaged domain | Check the DSN, `managed_domains`, PostgreSQL |
| Nothing happens | routing | Check `transport_maps` + `postmap`, and that `alias@…` is not in `aliases` |

Exit codes (to Postfix): `0` success **or** silent drop of an unauthenticated mail
(dropped without a bounce, to avoid sending *backscatter* to a forged envelope), `75`
(EX_TEMPFAIL) → Postfix retries later, `77` (EX_NOPERM) → permanent reject
(authenticated but unauthorized sender, or limit reached), `78` (EX_CONFIG) →
unreadable/invalid config.

Manual test of the binary (simulates Postfix's call):

```bash
printf 'From: john@example.com\r\nSubject: new\r\n\r\n' | \
  sudo -u postautoalias /opt/postautoalias/bin/postautoalias \
    "" "john@example.com" "alias@example.com" "example.com" "john@example.com" "203.0.113.7"
echo "exit=$?"
```

The 6th argument (`203.0.113.7`) simulates `${client_address}`; it only appears in the
rejection lines (syslog, tag `postautoalias`).

---

## 10. Security / hardening

- **Trusted identity = SASL**, never the `From` header (anti-spoofing). Only route the
  trigger address from an authenticated flow.
- **Two PostgreSQL roles**: Postfix has only **read-only** access to `aliases`; the
  password exposed in `pgsql-aliases.cf` allows nothing else.
- **Secrets**: `config.json` (`0640`, group `postautoalias`) and `pgsql-aliases.cf`
  (`0640`, group `postfix`) are never world-readable.
- **Anti-abuse limits** enabled by default (§5): they bound a compromised authorized
  account and a global flood. Tune them to actual usage.
- **Bounded audit log** (§5, §10.2): unauthenticated attempts are capped per hour in
  `audit_log`, and old rows are purged on a schedule.
- **Dedicated unprivileged user** (`postautoalias`, `nologin`) for execution.
- **Mandatory TLS** on submission (`smtpd_tls_security_level=encrypt`) so SASL
  credentials are not exposed.

### 10.1 Ban abuse with fail2ban

The bot logs every **rejection** to syslog (facility `mail`, tag `postautoalias`, hence
in `/var/log/mail.log`) with the **client IP** taken from `${client_address}`:

```
postautoalias[2451]: rejected unauthorized sender: client=203.0.113.7 sasl="john@example.com" from="…"
postautoalias[2460]: rejected unauthenticated sender: client=203.0.113.9 from="…"
```

- `rejected unauthorized`: **authenticated** client absent from `allowed_senders`
  (stolen/unauthorized SASL identity probing the trigger address).
- `rejected unauthenticated`: client **without SASL** reaching the trigger. If the
  `RCPT` block (§7.5) is in place, this case should not happen; the rule then acts as a
  safety net and detects probes.

> Prerequisite: the `${client_address}` argument must be present in `master.cf` (§7.2),
> otherwise the lines carry `client=-` and fail2ban has no IP to ban.

**Filter** `/etc/fail2ban/filter.d/postautoalias.conf`:

```ini
[Definition]
# We ban both rejection types. To target only compromised authorized accounts,
# replace "(?:unauthorized|unauthenticated)" with "unauthorized".
failregex = postautoalias(?:\[\d+\])?: rejected (?:unauthorized|unauthenticated) sender: client=<HOST>\b
ignoreregex =
```

**Jail** `/etc/fail2ban/jail.d/postautoalias.conf`:

```ini
[postautoalias]
enabled  = true
filter   = postautoalias
logpath  = /var/log/mail.log
backend  = auto
maxretry = 3
findtime = 1h
bantime  = 24h
# ports closed to the banned client (default iptables/nftables action)
port     = smtp,submission,submissions
```

Check the filter against the existing logs, then (re)load fail2ban:

```bash
# tests the regex and shows the matched IPs (0 real ban)
sudo fail2ban-regex /var/log/mail.log /etc/fail2ban/filter.d/postautoalias.conf

sudo systemctl reload fail2ban
sudo fail2ban-client status postautoalias
```

> Note: on a shared multi-domain server, a single NAT may hide several legitimate
> clients behind one IP. Adjust `maxretry`/`findtime`/`bantime` and, if needed,
> `ignoreip` for your trusted ranges.

### 10.2 Purge the audit log

`audit_log` keeps a row per request. `--purge-audit` deletes the rows older than
`audit.retention_days`, and the unauthenticated-attempt rows older than
`audit.unauthenticated_retention_days` (§5):

```bash
sudo -u postautoalias /opt/postautoalias/bin/postautoalias --purge-audit
# audit: purged 1234 rows (retention_days=365, unauthenticated_retention_days=30)
```

Exit code `0` on success, `78` for a config error, `69` when the database cannot be
reached or the DELETE fails. Run it daily, for example with a systemd timer:

```ini
# /etc/systemd/system/postautoalias-purge-audit.service
[Unit]
Description=postautoalias: purge old audit_log rows

[Service]
Type=oneshot
User=postautoalias
ExecStart=/opt/postautoalias/bin/postautoalias --purge-audit
```

```ini
# /etc/systemd/system/postautoalias-purge-audit.timer
[Unit]
Description=Daily postautoalias audit_log purge

[Timer]
OnCalendar=daily
RandomizedDelaySec=1h
Persistent=true

[Install]
WantedBy=timers.target
```

```bash
sudo systemctl daemon-reload
sudo systemctl enable --now postautoalias-purge-audit.timer
```

or with cron (`/etc/cron.d/postautoalias`):

```
17 4 * * * postautoalias /opt/postautoalias/bin/postautoalias --purge-audit
```

---

## 11. Updating

```bash
cd postautoalias && git pull
make build
sudo install -o root -g root -m 0755 bin/postautoalias /opt/postautoalias/bin/postautoalias
# no service restart: the next mail already uses the new binary.
```

If there are new migrations, apply them before deploying the binary:

```bash
psql "postgres://postautoalias:...@127.0.0.1/postautoalias" -f migrations/000X_xxx.sql
```

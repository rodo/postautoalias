# Security Policy

## Supported versions

Only the **latest release** receives security fixes. Fixes are not backported:
upgrade to the newest version listed on the
[Releases](https://github.com/rodo/postautoalias/releases) page.

## Reporting a vulnerability

**Do not open a public issue or pull request for a security problem.**

Report it privately through GitHub:
[**Report a vulnerability**](https://github.com/rodo/postautoalias/security/advisories/new)
(Security tab → *Advisories* → *Report a vulnerability*).

Please include:

- the affected version (`postautoalias --version`) or commit;
- a description of the issue and its impact;
- steps or a minimal message/configuration to reproduce it;
- any suggested fix, if you have one.

## What to expect

This project has a single maintainer; timelines are best effort.

- Acknowledgement of your report within **7 days**.
- A first assessment (accepted, needs more information, or declined) within
  **14 days**.
- For accepted issues, a fix in a new release, then a published GitHub
  Security Advisory crediting you (unless you prefer to stay anonymous).

Please give a reasonable delay before any public disclosure, ideally until a
fixed release is available.

## Scope

In scope: the code in this repository — the `postautoalias` binary, the SQL
migrations, the documented Postfix integration
([`docs/INSTALLATION.md`](docs/INSTALLATION.md)) and the release workflows.

Of particular interest:

- bypassing authentication or authorization (acting without a valid SASL
  identity, or as another user);
- creating, deactivating or redirecting aliases you do not own;
- bypassing the rate limits;
- SQL, header or command injection;
- making the bot send mail to third parties (backscatter, relay).

Out of scope:

- vulnerabilities in Postfix, PostgreSQL, the Go toolchain or other
  third-party software (report them upstream);
- issues that require a deployment deviating from the documented
  installation, or an already compromised host or database;
- findings from automated scanners without a demonstrated impact.

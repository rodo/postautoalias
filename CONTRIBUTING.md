# Contributing

> 🇫🇷 Une version française de ce guide est disponible : [`CONTRIBUTING_fr.md`](CONTRIBUTING_fr.md).

## Development rule: branch + Pull Request, never commit to `main`

`main` is protected. **No commit is ever pushed directly to `main`.** Every change —
code, docs, CI, dependencies — goes through a dedicated branch and a Pull Request.

### Workflow

```bash
# 1. start from an up-to-date main
git checkout main
git pull --ff-only origin main

# 2. create a dedicated branch
git checkout -b <type>/<short-description>     # e.g. feat/alias-expiry, fix/race-quota

# 3. commit on the branch, then push it
git push -u origin <type>/<short-description>

# 4. open the PR
gh pr create --fill --base main
```

### Conventions

- **Branch prefixes**: `feat/`, `fix/`, `docs/`, `chore/`, `refactor/`, `test/`,
  `ci/`, `sec/`.
- **CI must be green** before merging: `gofmt`, `go vet`, `go build`,
  `go test -race`, the PostgreSQL integration tests and `govulncheck`.
- **One PR = one coherent topic.** Keep diffs focused and reviewed.
- Merging into `main` is done **through the PR** (never a direct `push`), once
  review and CI have passed.

### Before opening the PR (locally)

```bash
export PATH=/usr/lib/go-1.26/bin:$PATH   # build with a supported Go (>= 1.26)
gofmt -l .            # must print nothing
go vet ./...
go test -race ./...
govulncheck ./...     # 0 reachable vulnerability
```

### Fuzzing

The functions that read sender-supplied data have native Go fuzz targets (`Fuzz*`
in `internal/mailmsg/fuzz_test.go`). `go test` only replays their corpus (`f.Add`
+ `testdata/fuzz/`). Actual fuzzing is **not** run on PRs: it runs only in the
`Release` workflow, 60 s per target. To run a target locally:

```bash
go test ./internal/mailmsg/ -run='^$' -fuzz='^FuzzParse$' -fuzztime=1m
```

An input that makes a target fail is written to
`internal/mailmsg/testdata/fuzz/<Target>/` (and printed in the workflow logs):
fix the bug and **commit that file**, it becomes a regression test. A fuzzing
failure during a release blocks the binary upload, but release-please has already
created the tag and the GitHub Release: publish a fix to get a new, complete
release.

### Releases (release-please)

Versions are computed automatically by
[release-please](https://github.com/googleapis/release-please) from the commit
messages, which must therefore follow **Conventional Commits**:

| Commit prefix | Effect on the version | CHANGELOG section |
|---|---|---|
| `feat:` | minor (1.2.0 → 1.3.0) | Features |
| `fix:` | patch | Bug Fixes |
| `sec:` | patch | Security |
| `perf:`, `docs:` | patch | Performance, Documentation |
| `refactor:`, `test:`, `ci:`, `chore:` | patch, not listed | — |
| `feat!:` or a `BREAKING CHANGE:` footer | major | — |

On every merge to `main`, release-please opens or updates a release PR
(`chore(main): release x.y.z`) with the next version and the `CHANGELOG.md`.
**Merging that PR** creates the `vx.y.z` tag and the GitHub Release; the `Release`
workflow then attaches the `linux/amd64` and `linux/arm64` binaries and
`checksums.txt`. Do not create tags by hand.

# Development Log

## 2026-12-28 — Toolchain provisioning (via Google Drive)

The sandbox cannot reach go.dev / proxy.golang.org / sum.golang.org, Debian
apt mirrors, or GitHub release assets, so the toolchain was supplied by the
user as Drive uploads and pulled through the Drive connector:

| File | Size | SHA-256 | Verification |
|---|---|---|---|
| `go1.27.5.linux-amd64.tar.gz` | 70,771,336 B | `174b28eaedab04ef98bf14ee72d24122d14f66fcde618c76028b61d9f88fff91` | **Matches the official go.dev index** (`sha256sum -c` OK) → installed to `/usr/local/go`; `go version` → `go1.27.5 linux/amd64` |
| `sqlite-tools-linux-x64-3550000.zip` | 2,782,892 B | `77e83378033c617c880d5ee6973a4900118193d2ab5003992b7094e82f48aa59` | Zip integrity OK (contains `sqlite3`, `sqldiff`, `sqlite3_rsync`) |

Notes / discrepancies handled:

- An unofficial GitHub mirror earlier published a *different* digest
  (`67e1b20e…`) for a same-named Go artifact. The official go.dev index was
  treated as authoritative; the Drive tarball matches go.dev exactly and was
  only executed after that check passed.
- The SQLite CLI build requires **GLIBC 2.38**; this host is Debian 12 with
  glibc 2.36, so `sqlite3` the CLI does not run here (`/lib/x86_64-linux-gnu/libm.so.6:
  version 'GLIBC_2.38' not found`). It was **not** installed. No impact on the
  plan: persistence will use the pure-Go SQLite driver (ADR-005), and the CLI
  was only ever for manual inspection on a suitable host.
- The Drive copies were removed from the workspace after installation
  (gitignored regardless); originals remain in the user's Drive.

## 2026-12-28 — Phase 0: research + architecture

Deliverables in `research/`: `RESEARCH.md`, `ALGORITHM_COMPARISON.md`,
`COMPILER_COMPARISON.md`, `ARCHITECTURE_DECISIONS.md` (ADR-001…009),
`SOURCES.md`; plus root `ARCHITECTURE.md` and this log. No benchmark numbers
are quoted anywhere — items needing measurement are listed as open questions.

## 2026-12-28 — Phase 1: compiling minimal runtime

Stdlib-only (zero external Go dependencies, ADR-008), ~2,480 lines incl. tests:

- `internal/brain` — Provider interface, Gateway (fallback/retry/timeout),
  MockProvider, OpenAI-compatible Chat Completions provider.
- `internal/agent` — bounded ReAct-style loop, structured events, audit
  records, verification gate, episodic-memory save.
- `internal/tools` — registry/dispatch; `list_files`, `read_file`,
  `write_file` (atomic writes, size caps). No shell tool (ADR-006).
- `internal/security` — workspace Jail (traversal + symlink escape), secret redaction.
- `internal/memory` — Store interface; in-memory + JSON-file backends.
- `internal/contextpack` — rune-budget context packing with reported drops.
- `internal/verify` — `go build ./...` verifier (direct binary, no shell),
  honest skip/fail states; NoopVerifier never reports success.
- `internal/config` — JSON file + `AGENT_GO_*` env; keys from env only.
- `cmd/agent-go` — `version` / `providers` / `doctor` / `run` CLI.

Verified results (this sandbox, `GOTOOLCHAIN=local`, offline):

```
$ sh scripts/check.sh
==> gofmt    clean
==> go vet   clean
==> go test  ok: agent, brain, config, contextpack, memory, security, tools, verify
             (28 test functions)
==> go build bin/agent-go OK
==> smoke: agent-go run --provider mock --json  → verified=true, episode saved
OK: all checks passed
```

Bugs caught by the test gate during this milestone (fixed, kept as regression
tests where applicable):

1. `*brain.Gateway` did not satisfy `brain.Provider` (missing `Name()`) —
   added `Gateway.Name()`.
2. Loop completion was inferred from `FinalAnswer != ""`, mishandling empty
   final answers — replaced with an explicit `finished` flag + tests for
   max-iteration and brain-failure partial results.

## Next (Phase 2)

SQLite-backed memory via pure-Go driver, test/lint verification layers,
search/edit tools. See `ARCHITECTURE.md` roadmap.

## 2026-12-28 — Phase 2: SQLite memory, richer verification, search/edit tools

**SQLite memory (`internal/memory/sqlite.go`, `store.go`).** New
`SQLiteStore` implements the existing `memory.Store` interface over a local
SQLite file (schema v1 stamped in `PRAGMA user_version`; episodes table with
`id` PK, created_at stored RFC3339Nano, `ORDER BY created_at DESC, rowid DESC`).
`memory.Open(path)` selects the backend by suffix: `.db/.sqlite/.sqlite3` (and
`:memory:`) → SQLite, anything else → JSON file, empty → in-memory. The CLI
closes the store when it implements `io.Closer`; `--memory-path` flag added;
`doctor` prints the selected backend. Instances verified on disk with
Python's `sqlite3` module (the Drive-supplied CLI still needs GLIBC 2.38).

**Driver deviation (ADR-010).** The planned pure-Go driver
(`modernc.org/sqlite`) is unfetchable from this sandbox: proxy.golang.org,
modernc.org and gitlab.com are unreachable, and although
`github.com/modernc-org/sqlite` mirrors the driver, its `modernc.org/libc`
dependency has no GitHub mirror (confirmed via `git ls-remote` probes).
Phase 2 therefore uses `github.com/mattn/go-sqlite3 v1.14.55` (cgo,
amalgamation, zero transitive Go deps, fetched via `GOPROXY=direct`), isolated
to one import behind `memory.Store`. Build-tagged `!cgo` stub: `CGO_ENABLED=0`
builds compile, keep JSON/in-memory memory, and fail SQLite requests
gracefully with `ErrSQLiteUnavailable`. Swap path back to modernc is
documented in `sqlite.go` and ADR-010. `make`/`scripts/check.sh` now set
`CGO_ENABLED=1` (gcc required for full builds/tests).

**Tools.** `search_files`: literal or regex (case-insensitive by default),
jailed root, skips `.git`/`.agent-data`/`bin`/`node_modules`/`__pycache__`,
binary-sniffed, 1 MiB/file, 100-match / 5000-file caps, `path:line:content`
output. `edit_file`: replaces exactly one occurrence of `old_text` (0 or >1
occurrences = error, file untouched), empty `new_text` deletes, atomic
temp+rename write shared with `write_file` (extracted `writeFileAtomic`).
Registry now wires five tools; traversal/symlink rules unchanged.

**Verification.** Shared direct-binary Go runner (no shell,
`GOTOOLCHAIN=local`, `GOPROXY=off`, `GOFLAGS=-mod=readonly`, redacted +
truncated output): `GoBuildVerifier` (refactored onto it), new
`GoVetVerifier` (`go vet ./...`) and `GoTestVerifier`
(`go test -count=1 ./...`, skipped when no `*_test.go`). `DefaultChain` =
build → vet → test, stops at first failure. Semantics tightened per ADR-009:
if every check skips (e.g. non-Go workspace), the chain reports
*unverified* instead of OK — confirmed live (`verified:false` with explicit
explanation in a plain-text workspace; `verified:true` with all three checks
in this repo).

Verified results (this sandbox, `GOTOOLCHAIN=local`, offline via module cache):

```
$ CGO_ENABLED=1 go vet ./...            clean
$ CGO_ENABLED=0 go vet ./...            clean
$ CGO_ENABLED=1 go test ./...           ok — 52 tests (Phase 1: 28), no FAIL/SKIP
$ CGO_ENABLED=0 go test ./...           ok
$ agent-go run --provider mock --memory-path mem.db --json
    verified:true (build+vet OK, test skipped: no tests), episode persisted;
    DB inspected via python sqlite3 (user_version=1, row present), 2nd run appends
$ agent-go (CGO_ENABLED=0 build) run --memory-path mem.db
    exit 1, graceful ErrSQLiteUnavailable message; JSON-memory run exit 0
$ sh scripts/check.sh                   gofmt/vet/test/build + JSON & SQLite smokes
```

Note: during this milestone, parallel same-file edits occasionally clobbered
each other (caught by `go vet`); fixes were reapplied sequentially/wholesale
and are covered by the regression tests above.

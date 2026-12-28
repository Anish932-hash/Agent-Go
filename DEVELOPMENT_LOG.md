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

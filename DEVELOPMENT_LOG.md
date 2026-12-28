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

## 2026-12-28 — Phase 3: audited shell tool (ADR-011) + repo-map context

**`run_command` (`internal/tools/run_command.go`).** Opt-in only: the CLI
registers it only when `shell_enabled`/`--shell` is set, and the tool
re-checks its policy in-process. Explicit argv executed directly (no shell
interpretation), bare program names only, resolved binary must be outside
the workspace, absolute-path arguments denied for every program. Built-in
policies: `go` (build|vet|test|fmt|list only; `-exec`/`-toolexec`/`-mod=mod`
denied; `-o` must stay in-workspace), `gofmt` (path args jailed), `git`
(status|diff|log|show|branch|rev-parse|ls-files; branch-mutating flags and
`--output`/`--ext-diff`/`--textconv` denied). Extra programs only via
validated `shell_allowlist`. Execution: jailed cwd (optional `cwd` arg),
stdin /dev/null, sanitized env (GIT_DIR/LD_* stripped; go pinned to
GOTOOLCHAIN=local/GOPROXY=off/-mod=readonly), timeout default 60s cap 600s
with Unix process-group kill, 64 KiB retained-output cap with byte counting.
Non-zero exits are observations; start failures are tool errors.

**Audit (`internal/security/audit.go`).** Append-only JSONL (0600) via
`AuditLogger` in `ToolContext` (wired from `Agent.Audit`). Every invocation,
allowed or denied, is recorded (argv per-element truncated + secret-redacted,
cwd, exit code, duration, output bytes). No logger ⇒ the tool refuses to
execute (fail-closed, unit-tested incl. through the agent loop); config
validation requires `shell_audit_path` when shell is enabled (verified via
config file: exit 1 with a clear message; note empty *env* values follow the
existing config convention of "unset", so the mandatory-audit default
applies). Doctor prints shell state; `--shell-allowlist` flag and
`AGENT_GO_SHELL_*` env vars added.

**Bugs caught by tests this milestone:** (1) the output-cap test showed the
echoed `$ argv` header itself bypassing the 64 KiB cap via a giant argument
— header now truncated to 500 runes, audit argv elements to 512; the test
now also generates oversized output via `printf %100000s` (a single 200 KB
argument exceeds MAX_ARG_STRLEN and cannot exec); (2) exec start-failures
(E2BIG etc.) were reported as exit_code=-1 observations — now tool errors;
(3) audit-log test caught `-token=...` / `--password value` forms leaking
through redaction — patterns strengthened (bare `token` key + flag-value
forms), with regression tests.

**Repo-map context (`internal/contextpack/repomap.go`).** One walk per run
(skip VCS/vendor/build/cache dirs; 5000-file and 256 KiB caps), files ranked
by declaration count, rendered as `path (N lines): decls` within
`repo_map_max_runes` (default 4000, 0 disables) with truncation reported in
a footer. Injected into the task message as a labelled hint to verify with
read/search tools. Extractors: Go package/type/func/const/var, Python
class/def, Markdown headings, generic fn/class for other source types.

Verified results (this sandbox, `GOTOOLCHAIN=local`, offline via module cache):

```
$ CGO_ENABLED=1 go test ./...    ok — 101 tests (Phase 2: 52), no FAIL/SKIP
$ CGO_ENABLED=0 go test ./...    ok — 97 tests (4 SQLite-only tests excluded)
$ go vet ./...                   clean in both CGO modes
$ agent-go doctor (shell on)     shell tool: enabled=true allowlist=[make echo] ...
$ agent-go run --shell (mock)    exit 0, verified:true (no run_command call made by mock brain;
                                 real executions are covered by unit/integration tests:
                                 go vet/build -o, git status, gofmt -l, sleep timeout kill,
                                 printf output cap, 19 denial cases all audit-logged)
$ agent-go run (shell_enabled, audit path "" in JSON config)   exit 1, validation error
$ sh scripts/check.sh            gofmt/vet/test/build + smokes (incl. --shell wiring)
```

Note: parallel same-file edits again clobbered each other during this
milestone (caught immediately by `go vet`); wiring edits were then applied
with a single sequential patch script. The shell tool remains off by
default; ADR-006's caution still governs any future widening.

## 2026-12-28 — Phase 4: held-out eval harness (`agent-go eval`, ADR-012)

**Harness (`internal/eval`).** Tasks are data (JSON): `setup` files into a
fresh temp workspace per task, `prompt`, machine-checkable `expect`
(file_exists/file_contains/file_not_contains/command scored host-side with
offline env), optional mock `script` (oracle responses). `RunAll` runs the
normal agent per task (fresh memory, verifier chain, shell only for
`requires_shell` tasks when enabled, audited in-workspace), isolates
failures/panics per task, and reports measured iterations/tool calls/
tokens/duration/verified + per-expectation results. Pass = error-free run
AND all expectations pass. No currency cost — no pricing table exists, none
invented. Strict task validation at parse time (unique ids, expectation
shapes, script tool names).

**Embedded held-out set (6 tasks):** create-text-file, fix-compile-error,
add-subtract-function, rename-symbol-everywhere (search+3 edits),
vet-fix-with-shell (run_command go vet -> fix -> re-vet; skipped unless
--shell), fix-failing-test. Each carries an oracle script + expectations
including host-side `go build/vet/test` commands.

**CLI (`agent-go eval`).** `--provider mock|openai`, `--model`, `--tasks`
(external/private sets), `--filter`, `--json-out`, per-task `--timeout`,
`--max-iterations`, `--shell/--shell-allowlist`, `--repo-map-runes`,
`--keep-workspaces`. Exit 1 unless >=1 task passes and none fail (skips are
not passes). Mock mode banners that it measures wiring, not model quality.

**Honesty boundary:** no live-provider evals were run in this sandbox (no
API key; provider egress blocked), so zero model-quality numbers are
claimed anywhere. Live mode is exercised only through the same code paths
the mock oracle drives (agent loop, tools, verifier, expectation scoring);
the first real numbers require `AGENT_GO_API_KEY` + network, e.g.
`agent-go eval --provider openai --model <name> --shell --json-out report.json`.

Verified results (this sandbox, `GOTOOLCHAIN=local`, offline):

```
$ agent-go eval --provider mock --shell
    6 passed, 0 failed, 0 skipped (all verified=true)   exit 0
$ agent-go eval --provider mock
    5 passed, 0 failed, 1 skipped (vet-fix-with-shell)  exit 0
$ agent-go eval --provider mock --tasks /tmp/heldout/tasks.json (external set)
    external-greet PASS                                 exit 0
$ agent-go eval --provider mock --tasks <set without script>
    per-task FAIL "has no script...", suite survives   exit 1
$ agent-go eval --provider mock --filter does-not-exist
    "no tasks matched"                                  exit 1
$ go test ./...   119 pass (CGO=1) / 115 pass (CGO=0), no FAIL/SKIP
$ sh scripts/check.sh   gofmt/vet/test/build + smokes incl. eval smoke
```

Harness self-checks in the test suite: deliberately wrong oracle is scored
failing; unknown expectation type fails honestly; parse validation rejects
8 malformed shapes; CLI exit-code matrix (pass/no-match/all-skipped/shell).
One environmental note: with `go` absent from PATH the same runs fail
command expectations + verification honestly (toolchain-not-found) — the
harness measures the environment it is given, it does not hide it.

## 2026-12-28 — Phase 5: provider routing tiers (ADR-013)

- `brain.TieredProvider`: routes `Request.Tier` (strong/fast/local,
  normalized) to per-tier providers; unconfigured tiers and (with
  `FallbackToDefault`) tier errors fall back to the default provider.
- Agent policy (`Agent.Routing`, `tierFor`): `phased` = strong on
  iteration 1 and after tool-error iterations, fast otherwise; `local`
  = local every request; `single`/empty = pre-Phase-5 behavior. Per-tier
  calls/input/output tokens recorded in `Result.TierStats` (copied from
  provider responses) — never estimated, no currency costs.
- Config: `routing_mode` (default `single`), `strong_model`,
  `fast_model`, `local_model`, `local_base_url` + `AGENT_GO_*` env;
  validation for openai phased/local model requirements; mock ignores
  tier models but exercises tier selection. CLI: `--routing`,
  `--strong-model`, `--fast-model`, `--local-model`, `--local-base-url`
  on `run` and `eval`; `doctor` prints the routing line; `eval` prints
  a `Tier usage:` summary and records `tier_stats` in the JSON report.
- Verified: 17 new tests (tiered routing/fallback/name, agent phased
  policy incl. error-recovery→strong and token attribution, local mode,
  single-mode no-stats, config env/validation, CLI builder incl. local
  base URL, eval phased A/B surface + CLI exit code). Full suites:
  **136 tests pass CGO=1 / 132 CGO=0**; `go vet` clean both modes;
  `scripts/check.sh` green incl. phased-routing eval smoke.
- Honesty note: mock-oracle tier numbers measure harness wiring only
  (scripted responses report zero tokens). Whether phased routing
  preserves success at lower cost needs live A/B eval runs; none have
  been run (no API key/egress in sandbox) and no quality/cost claims
  are made.

## 2026-12-28 — Phase 6: reflexion, parallel dispatch, live-mode plumbing (ADR-014/015)

User asked to do all three proposed items: (a) reflexion, (b) live-model
eval A/B, (c) tree-search/parallel execution. Outcomes, honestly split:

- **(a) Reflexion (ADR-014) — done.** Verification moved to the loop's
  finish point (still exactly once per declared-done) and now gates
  "done": on a real check failure with `--reflexion` enabled, one
  text-only critique call (task + summary + redacted/capped verifier
  output, tools not offered) is fed back and the loop continues on a
  bounded repair budget (`reflexion_max` default 1, range 0–5;
  `reflexion_repair_iterations` default `max_iterations`, range 0–64),
  then re-verifies. No-verifier/all-skipped/verifier-error never
  trigger. Critique calls are tier-attributed (strong in phased mode;
  first repair iteration is recovery→strong). Reflections recorded in
  memory (`[reflection]`) and `Result.Reflections`; eval per-task
  `reflections` + `Reflections:` summary for A/B runs. A failing
  critique call finishes the run unverified rather than failing it.
- **(c) Parallel tool execution (ADR-015) — done; tree search deferred
  with written rationale.** `--parallel-tools N` (config, default 4,
  range 0–16; 0/1 sequential) dispatches one response's calls
  concurrently under a worker semaphore. Outcomes reassemble in call
  order (deterministic history); same-path read/write/edit calls chain
  in call order via per-path done-channels acquired before the
  semaphore (no deadlock); panicking tools become error observations.
  Race detector clean on the agent package. Tree search deferred until
  eval attribution shows whether failures are wrong-first-step or
  incomplete-repair — branching multiplies cost before that is known.
- **(b) Live-model A/B — plumbing done, real-model runs impossible
  here.** No API keys in the sandbox and api.openai.com is unreachable
  (egress allowlist), so no real-model numbers exist. Instead: httptest
  coverage for the OpenAI-compatible provider (wire format, auth, usage
  parsing, error redaction, timeouts) and an end-to-end smoke of the
  real binary against a local OpenAI-compatible stub server. The smoke
  caught a real bug pre-fix: tool `arguments` arrive as a JSON string
  and were not unquoted, so live-mode tool calls failed to unmarshal
  (task FAIL, file never written). Fixed via `oaArguments`
  normalization (+ object-form passthrough); post-fix the stub eval
  passes in single mode, and in phased mode the stub log shows
  strong-m → fast-m → fast-m across real HTTP with correct per-tier
  token attribution. Stub results are plumbing evidence ONLY — they
  say nothing about any real model's quality or cost. To run the real
  A/B where network + key exist:
  `agent-go eval --provider openai --model <NAME> --filter <task>` vs
  `... --routing phased --strong-model <S> --fast-model <F>`, with and
  without `--reflexion`; compare `tier_stats`/`reflections`/pass rates
  in the JSON reports.
- Verified: 22 new tests (reflexion repair/disabled/brain-error/
  max-cycles/tier-attribution/no-signal, parallel overlap/order/
  sequential/same-path/panic, eval reflexion A/B pass+fail-honest,
  config defaults/env/validation, CLI flags incl. out-of-range
  rejection, OpenAI provider round-trip/error/timeout/arguments).
  Full suites: **158 pass CGO=1 / 154 CGO=0**; vet clean both modes;
  `go test -race ./internal/agent/` clean; `scripts/check.sh` green
  incl. new reflexion/parallel smoke. Pre-existing behavior preserved:
  with reflexion off (default) and parallel_tools=1, runs are unchanged.

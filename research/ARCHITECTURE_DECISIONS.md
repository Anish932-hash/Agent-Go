# Architecture Decision Records (Phase 0)

Format: context → decision → consequences. Status as of 2026-12-28.

## ADR-001 — Go, standard toolchain, single binary

**Context:** language choice (§ `COMPILER_COMPARISON.md`).
**Decision:** Go (`gc`), stdlib-first, one static binary per platform.
**Consequences:** trivial distribution; must hand-roll LLM client (accepted,
see ADR-002); no Python-style ecosystem shortcuts.

## ADR-002 — Model-independent brain gateway

**Context:** vendor lock-in would cap the project's usefulness; local models
(Ollama et al.) expose OpenAI-compatible APIs.
**Decision:** `brain.Provider` interface + `brain.Gateway` (fallbacks,
retries, timeouts) + providers for `mock` and `openai-compatible` wire
format. Wire-neutral types in between.
**Consequences:** adding a provider (Anthropic-native, Gemini-native, …) is a
new file implementing one interface; the agent loop never changes. Token
usage is carried on every response for future metering.

## ADR-003 — Bounded ReAct-style loop with independent verification

**Context:** `ALGORITHM_COMPARISON.md`.
**Decision:** iterate think/act/observe up to `max_iterations`; tool errors
return as observations; a verifier decides `verified`.
**Consequences:** runaway cost is structurally capped; "done" is never the
model's word alone; planner/reflector layers defer to eval data.

## ADR-004 — Workspace jail for all file access

**Context:** tool arguments are model-generated (untrusted). Repo content is
also untrusted (prompt injection).
**Decision:** every file tool resolves paths through `security.Jail`
(lexical + symlink-aware containment). Absolute paths outside the root,
`..` traversal, and symlink escapes are errors.
**Consequences:** even a fully compromised/hallucinating model cannot read
or write outside the workspace via v1 tools. Defense must be re-proven for
every new tool.

## ADR-005 — Storage interface before SQLite; boring persistence first

**Context:** memory needs outlive v1; early vector/DB choices would be
unmeasured guesses.
**Decision:** `memory.Store` interface; v1 backends = in-memory + JSON file
(atomic writes). Next backend: SQLite via a pure-Go driver
(`modernc.org/sqlite`) — embedded, no cgo, no server. (The optional
`sqlite3` CLI binary supplied for manual inspection requires GLIBC 2.38 and
does not run on this Debian 12 / glibc 2.36 host; the driver path is
unaffected. See `DEVELOPMENT_LOG.md`.)
**Consequences:** swapping storage never touches the agent; retrieval
sophistication must be justified by evals before it is built.

## ADR-006 — No shell/exec tool in v1

**Context:** arbitrary shell is the highest-risk capability and the hardest
to jail (it inherits the user's full environment).
**Decision:** v1 tools are only `list_files`, `read_file`, `write_file`.
Shell arrives later behind allowlist + timeouts + audit, as its own ADR.
**Consequences:** v1 agent cannot run tests itself — verification invokes
`go build` directly (no shell) from the host side instead. This is a
deliberate capability ceiling, reviewed each phase.

## ADR-007 — Secrets from environment only; redact everything else

**Context:** keys in config files/flags leak via git, history, process lists.
**Decision:** API keys read from `AGENT_GO_API_KEY`/`OPENAI_API_KEY` env at
call time; `security.RedactSecrets` applied to events, tool output, verifier
output, and provider HTTP errors.
**Consequences:** config dumps are always safe to print (see `doctor`);
redaction is best-effort pattern matching, documented as such — not a
substitute for not having secrets in the workspace.

## ADR-008 — Zero external Go dependencies in v1

**Context:** every dependency is supply-chain surface and build fragility
(this sandbox, for instance, cannot reach `proxy.golang.org`).
**Decision:** stdlib only for Phase 0/1. Future deps require an ADR naming
the measured need they serve.
**Consequences:** builds offline, anywhere, forever; some conveniences
(CLI frameworks, TOML parsers) deliberately reinvented in miniature or
deferred.

## ADR-009 — Honest verification states

**Context:** agents that overclaim success are worse than agents that admit
uncertainty.
**Decision:** `verified` is true only when a verifier actually ran and
passed; skipped checks say "skipped", absent verifiers say "unverified".
Noop verifier can never return OK.
**Consequences:** metrics and memory.md `verified` flags are trustworthy;
UI must render unverified results distinctly.

## ADR-010 — SQLite driver: mattn/go-sqlite3 (cgo) for now; modernc swap path

**Context:** ADR-005 planned SQLite via the pure-Go `modernc.org/sqlite`
driver, needing no cgo toolchain. In the Phase 2 dev sandbox that driver is
unfetchable: `proxy.golang.org`, `modernc.org` and `gitlab.com` are all
unreachable (egress allowlist), and while `modernc.org/sqlite` itself has an
official GitHub mirror (`github.com/modernc-org/sqlite`), its
`modernc.org/libc` dependency does not — verified by direct `git ls-remote`
probes. `github.com/mattn/go-sqlite3` (cgo, amalgamated SQLite, zero
transitive Go dependencies) *is* fetchable via `GOPROXY=direct`.
**Decision:** Use `mattn/go-sqlite3 v1.14.55`, isolated to a single import in
`internal/memory/sqlite.go` behind the existing `memory.Store` interface
(backend selected by path suffix in `memory.Open`). Guard the store with
build tags: the `!cgo` stub (`sqlite_nocgo.go`) makes `CGO_ENABLED=0`
builds compile and fail gracefully with `ErrSQLiteUnavailable` if SQLite is
requested, while JSON/in-memory backends keep working. This is an ADR-008
exception (first external dependency) justified by a concrete need:
durable, queryable episodic memory without a server.
**Consequences:** Full builds/tests now need `gcc` (`CGO_ENABLED=1` is the
default when gcc is present; `make`/`scripts/check.sh` set it explicitly).
Cross-compiling to a target without a C toolchain still yields a working
binary minus the SQLite backend. Swapping to the pure-Go driver later is a
two-line change (driver import + `sqliteDriverName` in `sqlite.go`) plus
`go.mod` — storage schema and all callers are unaffected.

## ADR-011 — Opt-in audited shell tool (`run_command`) + repo-map context

**Context:** ADR-006 banned shell execution in v1: arbitrary shell inherits
the user's full environment and is the largest risk multiplier. By Phase 3
the file-tool loop + independent verifier work, but the agent still cannot
run the project's own commands itself — verification had to be host-side
only. The research conclusion (RESEARCH.md §2/§6) is that the execution
environment is the product: the answer is a capability with a cage, not a
blanket ban or a blanket allow.
**Decision:** Add `run_command` as an opt-in tool (registered only when
`shell_enabled` / `--shell` is set; a defense-in-depth policy check inside
the tool refuses execution even if it was registered anyway):

- **No shell interpretation.** Explicit argv array, executed directly.
  Pipes/redirection/globs are literal arguments. Bare program names only
  (no path separators); the resolved binary must lie outside the workspace
  (no workspace trojans).
- **Allowlist by program + subcommand.** Built-ins: `go`
  (build|vet|test|fmt|list; `-exec`/`-toolexec`/`-mod=mod` denied, `-o`
  must stay in-workspace), `gofmt` (path arguments jailed), `git`
  (status|diff|log|show|branch|rev-parse|ls-files; branch-mutating flags
  and `--output`/`--ext-diff`/`--textconv` denied; global `-c`/`-C` are
  unreachable since argv[1] must be the subcommand). Absolute-path
  arguments are denied for every program. Users may add bare program
  names via `shell_allowlist` (config-validated) — documented as
  effectively arbitrary code execution inside the workspace.
- **Sandboxed execution.** CWD jailed (optional jailed `cwd` argument),
  stdin /dev/null, sanitized environment (GIT_DIR/LD_* overrides stripped;
  `go` gets GOTOOLCHAIN=local, GOPROXY=off, -mod=readonly; `git` gets cat
  pagers and no terminal prompts), hard timeout (default 60s, cap 600s,
  process-group kill on Unix), 64 KiB retained-output cap with byte
  counting. Non-zero exits are observations, not tool errors; start
  failures are tool errors.
- **Mandatory audit.** Every invocation — allowed or denied — appends a
  redacted JSONL entry (per-argument truncated argv, cwd, exit code,
  duration, output bytes) via `security.AuditLogger` to
  `shell_audit_path` (0600 file). No logger configured ⇒ the tool refuses
  to execute (fail-closed); config validation requires an audit path when
  shell is enabled. An audit-write failure after execution is surfaced to
  the model as an error including the output.

**Repo-map context (same phase):** `contextpack.BuildRepoMap` walks the
workspace once per run (skips VCS/vendor/build dirs; 5000-file/256KiB caps),
ranks files by declaration count, and renders
`path (N lines): decl, decl, …` within `repo_map_max_runes` (default 4000,
0 disables), reporting any truncation in a footer. It is injected into the
task message labelled as a hint to verify via read/search tools.

**Consequences:** The agent can now run builds/tests/git itself under
policy, and the audit log is the review surface for everything it executed.
Residual risks, accepted knowingly: allowlisted `go test` executes
workspace test code by design (same trust as a developer running tests);
user-added allowlist programs widen the cage by explicit choice;
process-group kill is Unix-only (non-Unix falls back to direct-child kill
plus WaitDelay). Shell remains off by default, and ADR-006's caution still
governs any future widening.

## ADR-012 — Eval harness: held-out tasks, expectation scoring, two modes

**Context:** RESEARCH.md §10 lists loop/planning/context/memory questions
that only measurement can answer, and the spec forbids fabricated
benchmarks. Phases 1–3 were built by judgement; Phase 4 needs the
instrument before Phase 5 tuning.
**Decision:** Data-driven held-out tasks (JSON): setup files, prompt,
expectations (`file_exists|file_contains|file_not_contains|command`),
optional oracle `script`. The runner (`internal/eval.RunAll`) executes
each task in a fresh temp workspace with the normal agent (tools,
verifier; shell only for `requires_shell` tasks when enabled), then
scores expectations host-side. Pass = run error-free AND every
expectation passes; the verifier verdict is reported alongside, never
conflated with the expectation score. One task's failure or panic never
aborts the suite. Reports record iterations, tool calls,
provider-reported tokens, and wall duration — measured values only. No
currency cost: there is no pricing table in-repo and none is invented.
Modes: (a) scripted-oracle mock — deterministic CI regression net for
loop/tool/verifier wiring, always labelled as measuring wiring, not
model quality; (b) live provider — the same tasks driven by a real
model, the only mode whose pass rates may be cited as quality evidence.
Task sets are files (`--tasks`), so genuinely held-out sets can live
outside the repo. Shell tasks skip (distinct from fail) when shell is
disabled; the CLI exits 1 unless at least one task passes and none fail.
**Consequences:** Loop/config changes (repo-map budget, max iterations,
shell on/off, provider/model) can now be A/B-measured in live mode
instead of argued. Mock-mode scores must never be quoted as capability
(the CLI banners this). Any live numbers recorded anywhere must name
provider+model, task-set ids, shell/repo-map settings, and date.

## ADR-013: Provider routing tiers (strong/fast/local)

**Status:** Accepted (implemented in Phase 5).

**Context.** A single model profile for every call wastes expensive
reasoning capacity on routine continuation steps, and offers no path to
fully local/offline operation behind a local OpenAI-compatible endpoint
(e.g. Ollama). The eval harness (ADR-012) should be able to measure
tiered vs single routing before any quality claims are made.

**Decision.**

- `brain.TieredProvider` routes `Request.Tier` ("strong", "fast",
  "local"; normalized case-insensitively) to per-tier providers and falls
  back to the default provider for unconfigured tiers or (when
  `FallbackToDefault`) for tier-provider errors. It implements the same
  `Provider` interface and composes with `Gateway` retries.
- Agent selection policy (bounded, deliberately simple — see
  `Agent.tierFor`):
  - `single` (default): tier "" — behavior identical to pre-Phase-5.
  - `phased`: iteration 1 and the iteration after a tool error → strong;
    routine continuations → fast. Rationale: planning and error recovery
    are where model quality matters most; continuing a working plan is
    cheaper on a fast model. This is a hypothesis to be measured by the
    eval harness, not an asserted result.
  - `local`: every request → local.
- Usage is attributed per tier as reported by providers (calls,
  input/output tokens copied from responses) in `Result.TierStats` and
  the eval report; no costs are estimated (no pricing table) and no
  quality numbers are claimed without live runs.
- Config: `routing_mode` (default `single`), `strong_model`,
  `fast_model`, `local_model`, `local_base_url` (falls back to
  `base_url`), env overrides `AGENT_GO_*`. Validation: `phased` with the
  openai provider requires `model|strong_model` and `model|fast_model`;
  `local` requires `local_model|model`. Mock mode ignores tier *models*
  but still exercises tier *selection* via scripts.
- `--routing/--fast-model/--strong-model/--local-model/--local-base-url`
  flags on `run` and `eval`; `doctor` prints the routing line.

**Consequences.** One new provider wrapper, one optional `Tier` field,
measured per-tier usage in eval. Unmeasured risk: whether phased routing
preserves task success at lower cost — the harness now records the data
needed, but no live-model A/B has been run (no API key/egress in the
sandbox), so the policy remains a stated hypothesis until measured.

**Alternatives considered.**

- Router LLM classifying each step: extra call per step, non-deterministic,
  harder to measure. Deferred.
- Tool-name-based routing (e.g. strong only for writes): plausible v2;
  the iteration/error signal is the safest v1 heuristic.

## ADR-014: Reflexion-style self-critique gated on verifier failure

**Status:** Accepted (implemented in Phase 6).

**Context.** The loop's verification was terminal: if `go build/vet/test`
failed after the model declared done, the run simply returned unverified
(Phase 2 design). The Reflexion paper (Shinn et al., 2023) shows that a
verbal self-critique of a failed attempt, fed back as context, improves
retry success — but only when the failure signal is real. Our verifier
already produces that signal; what was missing is the bounded retry.

**Decision.**

- Verification moves to the loop's finish point so it gates "done"
  (exactly one verification per declared-done, as before — no double
  runs). On failure, with reflexion enabled (`--reflexion` /
  `reflexion_enabled`, off by default), the agent spends ONE text-only
  brain call critiquing the failed attempt (task + final summary +
  verifier output, redacted and capped at 4000 runes; tools not
  offered, tool calls in the reply ignored), appends the critique as a
  user message, and continues with a repair budget (default:
  `max_iterations` extra iterations per cycle).
- Trigger discipline: only a check that actually ran and failed
  triggers reflexion. "No verifier", verifier errors, and all-checks-
  skipped (ADR-009 unverified) never trigger it — there is no failure
  signal to critique.
- Bounds: `reflexion_max` cycles per run (default 1, valid 0–5) and
  `reflexion_repair_iterations` per cycle (default `max_iterations`,
  valid 0–64) are config-validated. A failed critique call finishes the
  run unverified instead of failing it — completed work is never lost
  to a reflection error.
- The reflection is recorded in episodic memory (`[reflection]` task
  suffix) and in `Result.Reflections`/`ReflectionTexts`; the critique
  call is tier-attributed like any other (strong in phased mode — it is
  planning-grade reasoning — and the first repair iteration is a
  recovery iteration, hence strong too). Eval exposes per-task
  `reflections` counts for reflexion A/B runs.
- Cost honesty: reflexion is opt-in because it spends extra calls.
  Whether it raises pass rates per token is measurable with the harness
  (mock A/B proves the wiring; live A/B still pending provider access)
  and is not claimed here.

**Alternatives considered.**

- Reflect on every tool error: noisier signal, more calls; tool errors
  are already in-context observations the model can use directly.
- Free-form retry without critique (re-run with "try again"): wastes
  the verifier's diagnostic output; the critique is the point.
- Reflect inside the same iteration (model critiques its own tool
  results): conflates acting and judging; the verifier gate keeps the
  critique grounded in independent evidence.

## ADR-015: Parallel tool-call dispatch; tree search deferred

**Status:** Accepted (implemented in Phase 6).

**Context.** One response can carry several independent tool calls
(e.g. reading three files), but dispatch was strictly serial. Levels
of parallelism also matter for any future tree-search variant: branches
are just more calls. Separately, Phase 6 live-mode plumbing work
against a local OpenAI-compatible stub exposed a real wire bug: tool
`arguments` arrive as a JSON string and were passed to tools un-unquoted,
so live-mode tool calls failed to unmarshal (fixed in `oaArguments`;
covered by httptest round-trip tests and a stub-driven eval smoke —
stub numbers are plumbing evidence only, never model-quality claims).

**Decision.**

- `Agent.ParallelTools` (config `parallel_tools`, default 4, valid
  0–16; 0/1 = sequential; library default sequential) bounds concurrent
  dispatch of one response's calls via a worker semaphore.
- Results are always reported back in CALL ORDER (records and tool
  messages), so conversation history is deterministic regardless of
  completion order. Events may interleave.
- Same-path safety: read/write/edit calls sharing a `path` chain in
  call order (per-path done-channels built in batch order; waits occur
  before semaphore acquisition, so no deadlock). A read never races a
  write to the same file in one batch; the last write in call order
  wins, deterministically.
- Batching contract (documented on `dispatchBatch`): calls in one
  response are assumed independent by the caller. A dependent call
  belongs in the next iteration. This matches tool-use API semantics
  and keeps the loop honest rather than guessing dependencies.
- Panicking tools become error observations (per-call recover) —
  required under goroutines, applied on both paths.
- Audit: `run_command` audit logging is mutex-serialized in
  `AuditLogger`; parallel shell calls remain fully audited (entries
  may interleave in completion order, each entry still complete).

**Tree search: deferred, deliberately.** Full trajectory branching
(speculative branches scored by the verifier) multiplies cost by the
branching factor and needs a node-scoring policy we cannot yet justify
with data. The prerequisites shipped here instead: (1) parallel
dispatch (branches/calls can execute concurrently), (2) reflexion
(bounded linear repair with a grounded critique), and (3) eval
attribution (tier/reflection/token counts per task) to show WHERE
single-trajectory runs actually fail — wrong first step (branching
helps) vs. incomplete repair (reflexion helps). Revisit when live
A/B data identifies the dominant failure class.

**Alternatives considered.**

- Unbounded goroutine-per-call: resource exhaustion on shell-heavy
  batches; the semaphore is two lines and strictly safer.
- Global write lock (serialize all writes): simpler, but throws away
  parallel writes to distinct files; per-path chains are barely more
  code and obviously correct.
- Dependency inference between calls (path analysis across tools):
  over-engineering for v1; the batching contract puts the declaration
  of independence where it belongs — with the model that emitted them.

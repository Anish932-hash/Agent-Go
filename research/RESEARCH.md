# Phase 0 Research — Autonomous Developer Agents in Go

**Date:** 2026-12-28 · **Status:** Phase 0 (research) complete; conclusions feed
`ARCHITECTURE_DECISIONS.md` and root `ARCHITECTURE.md`.

> Method note: this document is qualitative synthesis. No benchmark numbers are
> quoted, because none were measured in this project yet. Where a claim would
> need a number, it is marked **to measure** and tracked as an open question
> rather than filled with borrowed figures. Sources are listed in `SOURCES.md`.

## 1. What an autonomous developer agent must do

Strip away branding and every credible system in this space is the same loop
with different emphasis:

```
perceive → plan → act (tools) → observe → verify → (reflect/repair) → remember
```

The differentiators are never the loop's existence; they are:

1. **The brain seam** — how models are called, swapped, retried, and metered.
2. **The tool surface** — what the model may touch, and how unsafe actions are
   made structurally impossible rather than merely discouraged in a prompt.
3. **Verification** — whether "done" is decided by the model or by independent
   checks (build, tests, linters, diff review).
4. **Memory & context** — what persists across steps and runs, and what is
   deliberately forgotten.
5. **Safety & observability** — containment of file/shell/network effects,
   secret hygiene, and a complete audit trail of decisions.

Agent-Go's architecture is organised exactly along those five axes.

## 2. Landscape (categories, not league tables)

| Category | Examples (representative) | Centre of gravity |
|---|---|---|
| IDE assistants | Copilot-style completion/class chat in editors | Human drives; model suggests |
| CLI pair-programmers | Aider and similar terminal workflows | Human steers turn-by-turn; strong repo-map context |
| Autonomous SWE agents | SWE-agent, OpenHands (formerly OpenDevin) | Agent drives; issue → patch → test loop, sandboxed execution |
| Cloud/CI agents | Hosted coding agents triggered by tickets/PRs | Async, ephemeral environments, PR as the deliverable |

Lessons that transfer to Agent-Go regardless of category:

- **Execution environment is the product.** The models are commodities; the
  sandbox, tool definitions, and verification harness are where correctness
  and safety actually live.
- **Repository context beats raw context size.** Systems that select relevant
  files/symbols outperform naive "stuff everything in" approaches as repos
  grow; context selection is a roadmap item, context *budgeting* is v1.
- **Tests are the contract.** Agents that run the project's own tests after
  editing converge far more reliably than agents that self-judge prose.

## 3. Agent algorithms

See `ALGORITHM_COMPARISON.md` for the full comparison. Summary: Agent-Go v1
uses a **bounded ReAct-style loop** (reason via tool calls, observe results,
repeat) with an explicit iteration cap, independent verification at the end,
and episodic memory of completed runs. Planning and reflection are layered
on *inside* that loop as the system matures, not instead of it — a planner
whose plans cannot execute is worse than no planner, and a reflector without
ground-truth signals (test results) reflects on noise.

## 4. Memory taxonomy

| Kind | Contents | Agent-Go status |
|---|---|---|
| Working (context) | Current conversation, tool observations | v1: message list + rune-budget packing (`contextpack`) |
| Episodic | Past runs: task, answer, tool count, verified? | v1: `memory.Store` (in-memory + JSON file). Phase 2: SQLite backend added (ADR-010) |
| Semantic | Facts about *this* workspace (architecture, conventions) | Later: generated/committed `AGENTS`-style docs, indexed |
| Procedural | Learned how-tos ("how this repo runs tests") | Later: must be reviewable; never silently self-modifying |

Two rules fall out of the research:

- **Memory is untrusted input.** Anything recalled from a past run (or read
  from a repo file) can contain prompt injection. Recalled episodes are
  labelled as possibly-stale hints in v1's prompt assembly, and memory must
  never grant capabilities — tools are still jail-checked every call.
- **Prefer boring persistence first.** A JSON file beats a vector database
  until there is a measured retrieval problem. SQLite (pure-Go driver) is
  the planned step up because it is embedded, transactional, and queryable
  without a server; embeddings/vector search is unjustified until Phase ≥4
  has data showing keyword/FTS retrieval insufficient.

## 5. Context engineering

Context is a budget, not a bucket. v1 policy, in order:

1. System prompt always present (fixed, version-controlled, reviewable).
2. Most recent observations win; oldest non-system messages dropped first
   when over budget, and drops are *reported* in events, not silent.
3. Tool outputs are capped at the tool layer (e.g. `read_file` 256 KiB) so a
   single observation cannot evict the task itself.
4. Per-model token accounting replaces the rune proxy once providers report
   usage (the field already exists on `brain.Response`).

**To measure:** at what task sizes does naive packing start hurting success
rate vs. summarisation/retrieval? Phase 4 eval harness should answer this
with real runs, not folklore.

## 6. Tool use & capabilities

Function/tool calling is now the standard seam (OpenAI Chat Completions
format and equivalents). Agent-Go defines its own wire-neutral tool types so
the loop never depends on one vendor's schema quirks.

Capability policy for v1 is **deny by default, add one tool at a time**:

- Present: `list_files`, `read_file`, `write_file` — all jailed to the
  workspace, symlink-aware, size-capped, writes atomic.
- Shell execution is absent by default. Arbitrary shell is the largest
  risk multiplier and the hardest to make safe; it arrives later behind
  allowlists, timeouts, and audit logging (see ADR-006).
- Every dispatch goes through the registry: unknown tool ⇒ error fed back
  to the model as an observation, never a crash and never a silent no-op.

## 7. Verification & evaluation

Verification is layered, weakest to strongest:

1. Model self-report ("I fixed it") — *not* evidence.
2. Structural checks: expected files exist / changed, diffs are sane.
3. Build: `go build ./...` (implemented, `verify.GoBuildVerifier`).
4. Project tests/lint: next layers, run by the verifier, not the model.
5. Held-out eval tasks with known-good outcomes: the only trustworthy way
   to compare prompts, models, or loop variants (**to build**, Phase 4).

Agent-Go's rule: `verified=false` is a first-class, honest outcome. A
`NoopVerifier` can never produce `verified=true`, and a skipped check says
"skipped" in its output.

## 8. Security threats (design drivers)

| Threat | Mitigation in v1 design |
|---|---|
| Path traversal / symlink escape via tool args | `security.Jail`: lexical + symlink-resolved containment on every file op |
| Secret leakage into logs/context | `security.RedactSecrets` on events, tool output, HTTP errors; keys only from env, never config/flags |
| Prompt injection in repo files / memory | Recalled/read content is data, not instructions; tools remain jail-checked; shell tool opt-in/allowlisted/audited (ADR-011) |
| Runaway loop (cost/hang) | Max iterations, per-call timeout at gateway, overall CLI timeout |
| Malformed model output | JSON-validity check on tool args; errors become observations |
| Supply chain | v1 has **zero** external Go dependencies (stdlib only); every future dep must pass review + pinning |
| Destructive/unbounded writes | Size caps, atomic write (temp+rename), workspace jail |

Residual risks accepted knowingly in v1: the OpenAI-compatible provider
trusts the configured endpoint with the task text (by design — that is the
service being used); redaction is best-effort pattern matching, not a DLP
system; there is no OS-level sandbox yet (Phase 3+).

## 9. The model gateway pattern

One interface (`brain.Provider`), one resilience wrapper (`brain.Gateway`:
ordered fallbacks, per-attempt timeout, bounded retry with backoff), many
dumb providers. This buys: model independence (the point of the project),
local-model support via the OpenAI-compatible wire format (Ollama/LM
Studio/vLLM style endpoints), deterministic tests via `MockProvider`, and a
single place to add metering/rate-limit policy later.

## 10. Open questions (to resolve with measurements, not opinions)

1. Which loop variant (pure ReAct vs. plan-first vs. reflect-on-test-failure)
   gives best success-per-token on *our* eval tasks?
2. When does context packing start costing accuracy, and does summarisation
   actually recover it?
3. Does episodic memory measurably help repeated-task performance, or does
   it mostly add injection/staleness risk?
4. Ollama-class local models: adequate for which tiers (planning vs. editing
   vs. summarising)? Probably tiered routing beats one-model-fits-all.
5. What verification depth is cost-effective before human review — build
   only, or build+tests+lint always?

**Phase 4 update (2026-12-28):** the eval harness now exists (`internal/eval`,
`agent-go eval`): held-out tasks with setup files and machine-checkable
expectations, scored host-side, reporting iterations/tool calls/tokens/
duration per task. Questions 1–3 and 5 above are now answerable by running
live evals and citing those numbers; mock-mode runs validate harness wiring
only. No live-model numbers have been recorded yet (no provider access in
the dev sandbox), so no quality claims are made.

**Phase 5 update (2026-12-28):** question 4's routing hypothesis now has
harness support (ADR-013): `brain.TieredProvider` (strong/fast/local),
deterministic agent policy (phased: first iteration and post-tool-error →
strong, routine continuations → fast; all-local mode), and per-tier
measured calls/tokens in `agent-go eval` reports. An LLM-based step
router remains a deferred alternative. Whether phased routing preserves
success at lower cost is still unmeasured — it needs live A/B runs
(`agent-go eval --provider openai --routing phased --strong-model …
--fast-model …`), and no live numbers exist in this repo yet.

**Phase 6 update (2026-12-28):** question 1's loop-variant comparison now
has two more measurable candidates. Reflexion (ADR-014): verifier-
gated self-critique — one text-only critique call per failed
verification (bounded cycles/repair budget, opt-in), grounded in
independent check output rather than the model's self-assessment.
Parallel tool dispatch (ADR-015) executes independent calls in one
response concurrently with deterministic result ordering and same-path
serialization. Tree search remains deferred: branching multiplies cost
before we know from eval attribution whether failures are dominated by
wrong first steps (branching helps) or incomplete repair (reflexion
helps). Live-mode plumbing was audited against a local stub and a real
wire bug (tool arguments sent as a JSON string, previously not
unquoted) was fixed and regression-tested; stub runs are plumbing
evidence only. Still no live-model numbers exist in this repo.

## 11. Phase 0 conclusions

1. Build the boring core exceptionally well: gateway, jailed tools,
   bounded loop, independent verification, honest memory.
2. Stdlib-only v1. Every dependency deferred must justify itself against a
   measured need.
3. Treat safety as architecture (jail, caps, redaction, allowlist+audit), not as
   prompt wording.
4. Ship an eval harness early (Phase 4) so later sophistication is chosen
   by data.

# Agent-Go Architecture

Model-independent autonomous developer agent in Go. Decisions and rationale:
`research/ARCHITECTURE_DECISIONS.md`. Research basis: `research/RESEARCH.md`.

## System diagram

```
                         ┌──────────────────────────────┐
  task (CLI) ──────────▶ │ agent.Agent (bounded loop)   │
                         │  plan→brain→tools→observe ↺  │
                         └──┬───────┬───────┬───────┬───┘
                            │       │       │       │
                    brain.Provider  │  memory.Store  verify.Verifier
                            │       │       │       │
                     ┌──────▼──┐  tools   ┌▼──────┐ ┌▼───────────────┐
                     │ Gateway │ Registry│ Mem / │ │ GoVerifiers    │
                     │ retry+  │ (jail)  │ JSON  │ │ (build/vet/test│
                     │ fallback│         │ file  │ │  shell)        │
                     └──────┬──┘         └───────┘ └────────────────┘
                   ┌────────┴─────────┐
              MockProvider      OpenAICompatibleProvider
              (tests/demos)     (any Chat-Completions endpoint)
```

Trust boundaries: the **model** and **workspace content** are untrusted;
tools only ever act through `security.Jail`; the host process (CLI) is the
only thing that touches `go build`, config, and API keys.

## Package map

| Package | Responsibility |
|---|---|
| `cmd/agent-go` | CLI: `version`, `providers`, `doctor`, `run`. Flags/env only — never secrets. |
| `internal/agent` | Cognition loop, events, result/audit records. |
| `internal/brain` | Provider interface, Gateway (retry/fallback/timeout), Mock + OpenAI-compatible providers. |
| `internal/tools` | Tool interface + registry; jailed file tools (list/read/write/edit/search) plus opt-in audited `run_command` (allowlisted go/gofmt/git policies + user extras, ADR-011). |
| `internal/security` | Workspace `Jail` (lexical + symlink containment) and secret redaction. |
| `internal/memory` | `Store` interface; in-memory, JSON-file, and SQLite episodic stores (backend by path suffix). Driver choice: ADR-010. |
| `internal/contextpack` | Context budgeting (keep system + newest, report drops) and repo-map building (declaration-ranked file/decl index within a rune budget). |
| `internal/eval` | Held-out task harness: setup files, machine-checkable expectations, per-task temp-workspace runner, JSON report (mock scripted-oracle + live modes). |
| `internal/verify` | Independent completion checks (`go build` + `go vet` + `go test`; honest skip/fail states — all-skipped = unverified). |
| `internal/config` | JSON config file + `AGENT_GO_*` env overrides. Keys never in config. |

## Data flow of a run

1. CLI resolves config (file → env), builds jail at the workspace root.
2. Agent seeds messages with the task plus labelled recent-episode hints.
3. Each iteration: pack context to budget → `Gateway.Complete` →
   either final answer (loop exits) or tool calls dispatched through the
   registry (errors become tool-role observations).
4. Loop bounded by `max_iterations` and caller context/timeout.
5. Verifier runs independently; its verdict sets `verified`.
6. Episode saved to memory; structured `Result` returned (JSON with `--json`).

## Security model (summary)

Jailed file access · shell tool opt-in-only, allowlisted, timeout-bounded,
and audit-logged (ADR-011) · env-only secrets · redaction on all
model/log-bound text · size caps on reads/writes · atomic writes ·
one external dependency (SQLite driver, ADR-010). Full threat table:
`research/RESEARCH.md` §8.

## Roadmap

| Phase | Scope | Gate |
|---|---|---|
| **0** | Research + ADRs (this doc set) | Docs reviewed; claims honest |
| **1** | Compiling minimal runtime (this milestone): gateway, jailed tools, loop, verify, memory, CLI | `go vet` + `go test ./...` + build green offline |
| **2** ✅ done | SQLite-backed memory, richer verifier (build+vet+test), search/edit tools | Done 2026-12-28 — 52 tests pass in cgo and non-cgo builds; loop unchanged by storage swap |
| **3** ✅ done | Audited allowlisted shell tool (`run_command`, ADR-011, opt-in); repo-map context selection | Done 2026-12-28 — deny/allow/audit/timeout/cap tests; audit mandatory, fail-closed without logger |
| **4** ✅ done | Eval harness with held-out tasks (`agent-go eval`); expectations scored host-side | Done 2026-12-28 — mock-oracle suite green in CI; live-mode numbers pending provider access (none fabricated) |
| **5** ✅ done | Provider routing tiers (strong/fast/local, ADR-013): deterministic tier selection, per-tier measured usage in eval | Done 2026-12-28 — tiered provider + agent policy + eval A/B surface tested; live-model A/B pending provider access (none fabricated) |
| **6** ✅ done | Reflexion gated on verifier failure (ADR-014); parallel tool dispatch (ADR-015); live-mode plumbing audit | Done 2026-12-28 — mock A/B wiring + stub-driven live smokes; real-model numbers still pending provider access |

## Provider routing tiers (ADR-013)

`brain.TieredProvider` sits behind the same `Provider` interface and
routes `Request.Tier` (`strong`/`fast`/`local`) to per-tier providers,
falling back to the default provider when a tier is unconfigured or
errors. The agent selects tiers deterministically: in `phased` mode,
iteration 1 and the iteration after a tool error use `strong`, routine
continuations use `fast`; in `local` mode every request uses `local`;
`single` (default) is unchanged behavior. Per-tier calls and
input/output tokens (copied from provider responses, never estimated)
are recorded in `Result.TierStats` and surfaced by `agent-go eval` for
A/B runs. Whether phased routing preserves success at lower cost is an
open, measurable hypothesis — no live-model A/B has been run yet.

## Reflexion and parallel dispatch (Phase 6)

Reflexion (ADR-014): verification now runs at the loop's finish point
and gates "done". If a real check ran and failed and reflexion is
enabled, one text-only critique call (task + summary + redacted/capped
verifier output) is fed back and the loop continues on a bounded repair
budget (`reflexion_max` cycles × `reflexion_repair_iterations`),
re-verifying at the next finish. No-verifier / all-skipped / verifier-
error outcomes never trigger it. Parallel dispatch (ADR-015): one
response's tool calls run concurrently up to `parallel_tools` workers
(default 4); outcomes are reassembled in call order, same-path
read/write/edit calls chain in call order, and panicking tools become
error observations. Full tree search is deferred until eval data shows
whether failures are wrong-first-step (branching helps) or incomplete
repair (reflexion helps). Phase 6 also fixed a live-mode wire bug found
via a local OpenAI-compatible stub: tool `arguments` arrive as a JSON
string and are now unquoted before dispatch (`oaArguments`).

## Non-goals (explicit)

- No fabricated benchmarks or capability claims — ever.
- No bypassing of the jail/verifier "for convenience"; limitations are
  surfaced as errors/events.
- No UI beyond the CLI until the core loop is proven by evals.

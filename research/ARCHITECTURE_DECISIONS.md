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

# Agent-Go

A production-quality, **model-independent autonomous developer agent** written in Go:
a brain gateway (any LLM provider, with fallbacks/retries), a bounded
plan→act→observe cognition loop, workspace-jailed tools, episodic memory,
independent verification, and security controls throughout.

> **Status:** Phase 0 (research + architecture), Phase 1 (compiling minimal
> runtime), Phase 2 (SQLite memory; build+vet+test verification; search/edit
> tools), Phase 3 (opt-in audited `run_command` shell tool; repo-map
> context), Phase 4 (held-out eval harness), Phase 5 (provider
> routing tiers, ADR-013), and Phase 6 (verifier-gated reflexion,
> parallel tool dispatch, live-mode plumbing fixes; ADR-014/015)
> complete. One external Go
> dependency (the SQLite driver, ADR-010) — everything else is standard
> library. See `DEVELOPMENT_LOG.md` and `ARCHITECTURE.md`.

## Quickstart

```sh
# Requires Go ≥ 1.27 (any recent Go works; go.mod says 1.27)
make check                 # gofmt + vet + tests + build
go build -o bin/agent-go ./cmd/agent-go

./bin/agent-go version
./bin/agent-go doctor
./bin/agent-go providers

# Deterministic demo (no network, no API key):
./bin/agent-go run --provider mock --task "say hello"

# Real model (any OpenAI-compatible endpoint: OpenAI, Ollama, LM Studio, …):
export AGENT_GO_API_KEY=...          # or OPENAI_API_KEY
export AGENT_GO_MODEL=gpt-4o-mini    # your model name
./bin/agent-go run --provider openai --workspace . \
  --task "Add a short README section describing how to run the tests"
```

Local models work the same way with a base URL, e.g.
`AGENT_GO_BASE_URL=http://localhost:11434/v1` for Ollama-style servers.

## CLI

| Command | Purpose |
|---|---|
| `agent-go version` | Build/version info |
| `agent-go providers` | List providers + active config (key shown only as present/absent) |
| `agent-go doctor` | Check config, workspace jail, Go toolchain, API-key presence |
| `agent-go run --task "…"` | Run one task end-to-end. `--json` for structured result. |

Configuration: optional JSON file (`agent.json`, see
`configs/agent.example.json`) overridden by `AGENT_GO_*` environment variables
(`AGENT_GO_PROVIDER/MODEL/BASE_URL/WORKSPACE/MAX_ITERATIONS/MEMORY_PATH/REQUEST_TIMEOUT_SECONDS`).
**API keys are read from the environment only** (`AGENT_GO_API_KEY` or
`OPENAI_API_KEY`) — never from config files or flags.

## Evaluation

`agent-go eval` runs held-out tasks (`internal/eval/tasks.json`, or
`--tasks your-set.json` for a private set held outside the repo): fresh temp
workspace per task, expectations scored host-side (file contents,
`go build`/`vet`/`test`), JSON report via `--json-out`. Exit 1 unless at
least one task passes and none fail; shell tasks skip without `--shell`.
`--provider mock` runs each task's scripted oracle — it proves the
loop/tools/verifier wiring deterministically, **not** model quality. Live
mode (`--provider openai --model NAME`, needs an API key + network) is how
real scores are measured. No currency costs are reported: there is no
pricing table in this repo, and none will be invented.

Provider routing tiers (Phase 5, ADR-013): `run`/`eval` accept
`--routing single|phased|local` plus `--strong-model`, `--fast-model`,
`--local-model`, `--local-base-url` (or `AGENT_GO_*` env). In `phased`
mode the first iteration and the iteration after a tool error use the
strong model; routine continuations use the fast model. In `local` mode
every request goes to the local endpoint (e.g. Ollama). Per-tier calls
and tokens are reported by `eval` (`Tier usage:` line, `tier_stats` in
the JSON report) — copied from provider responses, never estimated.
Whether phased routing preserves task success at lower cost is a
hypothesis the harness can now measure; no live A/B results exist yet.

Reflexion (Phase 6, ADR-014): with `--reflexion`, a failed verification
no longer ends the run — the agent spends one text-only call critiquing
its failed attempt (verifier output included, redacted/capped), then
continues on a bounded repair budget and re-verifies. Bounded by
`reflexion_max` cycles (default 1) and reported per task in eval
(`reflections` count, `Reflections:` summary line) for A/B runs.
Parallel tool dispatch (ADR-015): `--parallel-tools N` (default 4)
runs one response's independent tool calls concurrently; results always
return in call order and same-path calls serialize. Full tree search is
deliberately deferred (ADR-015 explains why). Live-mode plumbing was
verified end-to-end against a local OpenAI-compatible stub — including
a real bug fix for tool-argument wire format — but stub runs measure
plumbing only; real-model A/B still needs provider access (none in the
dev sandbox, no numbers invented).

## How it works

```
task → bounded agent loop → brain gateway (mock | openai-compatible)
                            → jailed tools (list/read/write/edit/search files; opt-in audited run_command)
                            → independent verification (go build)
                            → episodic memory (in-memory / JSON / SQLite)
```

Design documents:

- `ARCHITECTURE.md` — system diagram, package map, roadmap
- `research/RESEARCH.md` — Phase 0 research (landscape, memory, context, security)
- `research/ALGORITHM_COMPARISON.md` — loop strategies compared; bounded ReAct chosen
- `research/COMPILER_COMPARISON.md` — Go vs Rust/Python/TS; why Go
- `research/ARCHITECTURE_DECISIONS.md` — ADRs 001–015
- `research/SOURCES.md` — sources incl. toolchain checksum verification

## Security model

- **Workspace jail:** every file operation is confined to the workspace —
  `..` traversal, absolute escapes, and symlink escapes are rejected.
- **No shell tool in v1:** capabilities are added one reviewed tool at a time.
- **Secret hygiene:** keys via environment only; outputs/events/errors are
  passed through secret redaction.
- **Bounded everything:** max iterations, per-request timeouts, read/write
  size caps, atomic file writes.
- **Honest verification:** `verified=true` only when checks actually ran and
  passed; skipped/absent checks are reported as such.

## Development

```sh
make check   # gofmt check + go vet + go test ./... + go build
make test
make run-demo
```

Requires Go on `PATH` (`/usr/local/go/bin` in the dev sandbox; see
`DEVELOPMENT_LOG.md` for how the toolchain was provisioned and verified).

SQLite builds/tests need `gcc` with `CGO_ENABLED=1` (the default when gcc is
present; `make` sets it). `CGO_ENABLED=0` builds still work with JSON or
in-memory memory — the SQLite backend then reports itself unavailable
instead of failing to compile.

## Roadmap

Phase 2 (done): SQLite memory, build+vet+test verification, search/edit
tools. Phase 3 (done): audited allowlisted shell tool + repo-map context. Phase 4 (done): held-out eval harness (`agent-go eval`, mock oracle + live modes). Phase 5 (done): provider routing tiers (strong/fast/local). Phase 6 (done): reflexion gated on verifier failure; parallel tool dispatch; tree search deferred with rationale; live-mode wire fixes (ADR-014/015). Details in `ARCHITECTURE.md`.

## Limitations (honest list)

- Shell access is opt-in (`--shell` / `shell_enabled`, off by default): allowlisted
  programs only (built-in go/gofmt/git policies + explicit user extras), no shell
  interpretation, hard timeouts, mandatory audit log (ADR-011). Still no network tools.
- Context management is budget-trimming only (no summarisation/retrieval yet).
- Episodic memory backends: in-memory, JSON file, SQLite (by path suffix;
  SQLite needs a cgo build — see ADR-010).
- No eval-derived quality claims are made anywhere in this repo — yet. The Phase 4
  harness measures honestly in live mode, but the dev sandbox has no provider access,
  so only mock-oracle (wiring) numbers exist so far.

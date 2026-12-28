# Agent-Go

A production-quality, **model-independent autonomous developer agent** written in Go:
a brain gateway (any LLM provider, with fallbacks/retries), a bounded
plan→act→observe cognition loop, workspace-jailed tools, episodic memory,
independent verification, and security controls throughout.

> **Status:** Phase 0 (research + architecture) and Phase 1 (compiling minimal
> runtime) complete. Zero external Go dependencies — builds offline with the
> standard library only. See `DEVELOPMENT_LOG.md` and `ARCHITECTURE.md`.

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

## How it works

```
task → bounded agent loop → brain gateway (mock | openai-compatible)
                            → jailed tools (list/read/write files)
                            → independent verification (go build)
                            → episodic memory (in-memory / JSON, SQLite next)
```

Design documents:

- `ARCHITECTURE.md` — system diagram, package map, roadmap
- `research/RESEARCH.md` — Phase 0 research (landscape, memory, context, security)
- `research/ALGORITHM_COMPARISON.md` — loop strategies compared; bounded ReAct chosen
- `research/COMPILER_COMPARISON.md` — Go vs Rust/Python/TS; why Go
- `research/ARCHITECTURE_DECISIONS.md` — ADRs 001–009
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

## Roadmap

Phase 2: SQLite memory (pure-Go driver), test/lint verification, search/edit
tools. Phase 3: audited shell tool (new ADR). Phase 4: eval harness with
held-out tasks. Phase 5: model tier routing. Details in `ARCHITECTURE.md`.

## Limitations (honest list)

- v1 file tools only; no shell, no network tools, no git tool yet.
- Context management is budget-trimming only (no summarisation/retrieval yet).
- Episodic memory is JSON-file backed; SQLite lands in Phase 2.
- No eval-derived quality claims are made anywhere in this repo — yet.

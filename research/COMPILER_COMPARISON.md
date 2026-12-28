# Implementation Language / Toolchain Comparison

**Date:** 2026-12-28 · The project mandate is Go; this document records *why*
that mandate is sound, what it costs, and how the costs are mitigated — so the
choice is re-examinable rather than tribal.

## Candidates

| Dimension | **Go** (`gc`, chosen) | Rust | Python | TypeScript/Node |
|---|---|---|---|---|
| Single static binary | Yes, trivially | Yes | No (interpreter + env) | No (runtime + `node_modules`) |
| Startup / memory footprint | Low | Low | Medium–High | Medium |
| Concurrency model | Goroutines + channels; simple, effective for I/O-bound agent work | Async ecosystem powerful but steep | asyncio; GIL limits CPU parallelism | Event loop; fine for I/O |
| Type safety | Static, simple, fast compile | Strongest (borrow checker) | Dynamic; typing optional | Static-ish with friction at JS edges |
| LLM/agent ecosystem | Thinnest — must build gateway (done, stdlib HTTP) | Growing, fragmented | Richest (every SDK first) | Rich |
| SQLite options | `modernc.org/sqlite` pure-Go (planned), `mattn/go-sqlite3` cgo | `rusqlite` (bundled or links system) | `sqlite3` in stdlib | `better-sqlite3` (native) |
| Build/deploy friction | Lowest: `go build`, one binary, cross-compile trivial | High (toolchain, compile times) | Env management per machine | Version sprawl |
| Agent-loop suitability | Excellent: loop is I/O + text processing | Excellent but slower to develop | Good for prototyping | Good |

### Go toolchain variants considered

| Variant | Verdict |
|---|---|
| `gc` (standard Go compiler, `/usr/local/go`) | **Chosen.** Reference implementation, best tooling (`go vet`, race detector, pprof), module ecosystem. |
| `gccgo` | Rejected: slower development pairing, weaker tooling story, no benefit for this workload. |
| TinyGo | Rejected for the agent binary (embedded/WASM focus, incomplete stdlib surface); irrelevant to a CLI agent. |

## Costs of Go (accepted knowingly)

1. **Thinnest LLM SDK ecosystem.** Mitigated by design: `brain` gateway is
   ~hand-rolled stdlib HTTP against the de-facto-standard Chat Completions
   wire format; no vendor SDK is needed to be model-independent.
2. **No stdlib SQLite driver.** Mitigated by the storage-interface seam and
   the planned pure-Go driver (`modernc.org/sqlite`); cgo avoids the
   single-binary purity we want.
3. **Verbosity in error handling.** Accepted; `fmt.Errorf("…: %w", err)`
   discipline + wrapping keeps it auditable.

## Decision

**Go with the standard `gc` toolchain** (verified install: go1.27.5
linux/amd64, SHA-256 `174b28ea…88fff91` matching the official go.dev index —
see `SOURCES.md`). The workload — orchestrate model calls, tools, files, and
processes — is I/O-bound text/JSON plumbing where Go's concurrency, static
binaries, and fast builds dominate; ecosystem thinness is precisely the part
this codebase builds itself.

# Sources

Accessed/verified 2026-12-28 unless noted. No benchmark figures from these
sources are quoted in Phase 0 docs (see `RESEARCH.md` method note).

## Toolchain integrity (the reason we can run Go at all)

- **Go downloads index** — https://go.dev/dl/ — official SHA-256 for
  `go1.27.5.linux-amd64.tar.gz` is
  `174b28eaedab04ef98bf14ee72d24122d14f66fcde618c76028b61d9f88fff91`.
  The tarball supplied via Google Drive hashes to exactly this value
  (`sha256sum -c` OK), so it was installed to `/usr/local/go`.
  *Note:* an unofficial mirror published a different digest
  (`67e1b20e…cf56`) for a same-named artifact earlier in this session; the
  official go.dev index was treated as authoritative and the mismatch was
  resolved in its favour before executing anything.
- **SQLite downloads** — https://www.sqlite.org/download.html — format of the
  supplied `sqlite-tools-linux-x64-3550000.zip` (contains `sqlite3`,
  `sqldiff`, `sqlite3_rsync`). Operational finding: that build requires
  GLIBC 2.38; this host (Debian 12) provides 2.36, so the CLI cannot run
  here. Immaterial to the plan: persistence uses a pure-Go driver, the CLI
  was only ever for manual inspection.

## Agent-loop literature (design references)

- ReAct: Yao et al., "ReAct: Synergizing Reasoning and Acting in Language
  Models" — https://arxiv.org/abs/2210.03629
- Reflexion: Shinn et al., "Reflexion: Language Agents with Verbal
  Reinforcement Learning" — https://arxiv.org/abs/2304.06942
- Plan-and-Execute / ReWOO: see `ALGORITHM_COMPARISON.md` discussion;
  canonical references to be pinned in Phase 4 eval work.

## Reference implementations (landscape survey)

- SWE-agent — https://github.com/SWE-agent/SWE-agent
- OpenHands — https://github.com/All-Hands-AI/OpenHands
- Aider — https://aider.chat

## Provider wire format

- OpenAI Chat Completions API (and compatible servers) —
  https://platform.openai.com/docs/api-reference/chat/create
  Agent-Go implements only the subset in `internal/brain/openai.go`:
  messages, tools, tool_calls, usage.

## Storage

- `github.com/mattn/go-sqlite3` v1.14.55 — https://github.com/mattn/go-sqlite3
  (Phase 2 driver; fetched via `GOPROXY=direct` from GitHub because
  proxy.golang.org, modernc.org and gitlab.com are unreachable from the
  dev sandbox. See ADR-010 for why this cgo driver replaced the planned
  pure-Go driver, and the one-file swap path back.)
- `modernc.org/sqlite` (pure Go) — https://pkg.go.dev/modernc.org/sqlite
  (planned replacement driver once fetchable. Its official GitHub mirror
  is https://github.com/modernc-org/sqlite, but its `modernc.org/libc`
  dependency has no GitHub mirror — that is what blocked it here.)

## Security

- OWASP Top 10 for LLM Applications — https://owasp.org/www-project-top-10-for-large-language-model-applications/
  (prompt injection, sensitive information disclosure, excessive agency —
  the three threats that map directly onto ADR-004/006/007)

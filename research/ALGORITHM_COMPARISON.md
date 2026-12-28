# Algorithm Comparison — Agent Loop Strategies

**Date:** 2026-12-28 · Qualitative comparison; no benchmark was run for this
document (**to measure** items are tracked in `RESEARCH.md` §10). Ratings are
engineering judgement about control/cost/testability properties, not accuracy
claims about any specific model.

## Candidates

| Strategy | Idea in one line |
|---|---|
| **ReAct** (Yao et al., 2022) | Interleave reasoning traces with tool actions: think → act → observe → repeat |
| **Plan-and-Execute** | Produce a full plan up front, then execute steps (replanning allowed on failure) |
| **Reflexion** (Shinn et al., 2023) | Verbal self-critique fed into the next attempt after a failed episode |
| **Tree search** (ToT/MCTS-flavoured) | Branch over candidate actions/reasoning paths, score, backtrack |
| **ReWOO** | Plan all tool calls first (planner/worker split), reducing round-trips |
| **Bounded hybrid (chosen)** | ReAct core + iteration cap + independent verification + episodic memory; plan/reflect layered in when signals exist |

## Comparison

| Criterion | ReAct | Plan-and-Execute | Reflexion | Tree search | ReWOO | Bounded hybrid |
|---|---|---|---|---|---|---|
| Tight-loop latency | Medium (1 call/step) | Low after planning | High (whole episodes retried) | Very high (branching) | Low (plan once) | Medium |
| Token cost | Medium | Low–Med | High | Very high | Low | Medium, capped |
| Error recovery | Good (observations steer next step) | Brittle if plan is wrong; needs replanner | Good across episodes, slow within | Best in theory, expensive in practice | Poor (plan fixed before observations) | Good (ReAct recovery + verify gate) |
| Determinism / testability | High with scripted mocks | High | Medium | Low (search nondeterminism) | High | High |
| Failure visibility | Step-level traces | Plan-level traces | Episode-level | Hard to audit | Plan-level | Step + verify traces |
| Tool-result dependence | Native | Delayed | Delayed | Native | Weak (tools planned blind) | Native |
| Implementation complexity | Low | Medium | Medium | High | Medium | Low now, grows by accretion |

## Reading

- **ReAct** is the right core for a *developer* agent because tool
  observations (compiler errors, file contents, test output) are the most
  valuable steering signal available, and only interleaved loops consume
  them promptly.
- **Plan-and-Execute** earns its keep on long, well-understood tasks, but a
  wrong up-front plan executed confidently is a classic failure mode; it
  becomes attractive *after* the ReAct core can execute plan steps reliably.
- **Reflexion** needs a ground-truth signal to reflect *on*. Agent-Go's
  verifier output (build/test results) is exactly that signal — so the
  planned form is "reflect on verifier failure, then retry", not free-form
  self-critique.
- **Tree search** multiplies cost by branching factor in a domain (code
  editing) where most branches are obviously wrong after one cheap tool
  call. Revisit only if evals show single-path traps.
- **ReWOO** optimises round-trips at the expense of the observations that
  make dev tasks tractable. Wrong trade for v1.

## Decision

**Bounded hybrid, ReAct-first** (implemented in `internal/agent`):

1. Bounded iterations (runaway/cost guard) — non-negotiable.
2. Tool errors are observations, not crashes — recovery is in-loop.
3. Independent verification gates "done".
4. Planning/reflection are *future layers* added when eval data (Phase 4)
   shows they pay for their tokens.

This keeps v1 small, deterministic to test (`MockProvider` scripts whole
episodes), and honest about failure — the properties every later layer needs.

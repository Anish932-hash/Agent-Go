// Package agent is Agent-Go's cognition loop:
//
//	plan (system prompt + memory hints) -> brain -> tools -> observe ->
//	repeat (bounded) -> verify -> remember
//
// It owns no provider logic and no tool implementations; it orchestrates
// brain.Provider, tools.Registry, memory.Store and verify.Verifier behind
// small interfaces so each can evolve independently.
package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/anish932-hash/agent-go/internal/brain"
	"github.com/anish932-hash/agent-go/internal/contextpack"
	"github.com/anish932-hash/agent-go/internal/memory"
	"github.com/anish932-hash/agent-go/internal/security"
	"github.com/anish932-hash/agent-go/internal/tools"
	"github.com/anish932-hash/agent-go/internal/verify"
)

// DefaultSystemPrompt is used when Agent.SystemPrompt is empty.
const DefaultSystemPrompt = `You are Agent-Go, an autonomous software development agent.

Rules:
- Work only inside the workspace using the tools provided. Paths are relative to the workspace root.
- Prefer reading before writing. When you create or change files, keep changes minimal and complete.
- Use tool calls for actions; do not claim an action happened unless a tool result confirms it.
- When the task is complete, reply with a concise final summary: what changed, and how it was verified.
- Never invent tool results, file contents, or test outcomes. If something fails, say so and adapt.`

// ErrMaxIterations is returned when the loop exhausts its iteration budget
// without a final answer.
var ErrMaxIterations = errors.New("agent: max iterations reached without a final answer")

// Event is a structured progress record. Events are observation points for
// CLIs/logs; they carry no capabilities.
type Event struct {
	Type    string    `json:"type"` // iteration_start, tool_call, tool_result, final, verify, error
	Message string    `json:"message"`
	At      time.Time `json:"at"`
}

// EventFunc receives agent events.
type EventFunc func(Event)

// ToolCallRecord is the audit trail of one dispatched tool call.
type ToolCallRecord struct {
	Name       string    `json:"name"`
	Arguments  string    `json:"arguments,omitempty"`
	Result     string    `json:"result,omitempty"`
	Error      string    `json:"error,omitempty"`
	StartedAt  time.Time `json:"started_at"`
	DurationMs int64     `json:"duration_ms"`
}

// Result is the outcome of a Run.
type Result struct {
	Task         string           `json:"task"`
	FinalAnswer  string           `json:"final_answer"`
	Iterations   int              `json:"iterations"`
	ToolCalls    []ToolCallRecord `json:"tool_calls,omitempty"`
	Verified     bool             `json:"verified"`
	VerifyOutput string           `json:"verify_output,omitempty"`
	Model        string           `json:"model,omitempty"`
	InputTokens  int              `json:"input_tokens,omitempty"`
	OutputTokens int              `json:"output_tokens,omitempty"`
	EpisodeID    string           `json:"episode_id,omitempty"`
	// TierStats records per-tier brain usage when routing is enabled:
	// calls and provider-reported tokens attributed to the tier that was
	// requested for that iteration. Absent in single-provider mode.
	TierStats map[string]TierStat `json:"tier_stats,omitempty"`
	// Reflections counts self-critique cycles triggered by a failed
	// verification (ADR-014); ReflectionTexts holds them in order.
	Reflections     int      `json:"reflections,omitempty"`
	ReflectionTexts []string `json:"reflection_texts,omitempty"`
}

// TierStat aggregates measured usage for one routing tier.
type TierStat struct {
	Calls        int `json:"calls"`
	InputTokens  int `json:"input_tokens"`
	OutputTokens int `json:"output_tokens"`
}

// Agent runs tasks. Zero values are safe where documented.
type Agent struct {
	Brain           brain.Provider // required (usually *brain.Gateway)
	Tools           *tools.Registry
	Jail            *security.Jail  // required: the workspace jail for tools
	Memory          memory.Store    // optional
	Verifier        verify.Verifier // optional; nil = unverified
	SystemPrompt    string
	MaxIterations   int // <=0 means 8
	MaxContextRunes int // <=0 means contextpack.DefaultMaxRunes
	// RepoMapMaxRunes bounds the repo-map section added to the task
	// prompt (0 = disabled, the default for library users; the CLI sets
	// it from config).
	RepoMapMaxRunes int
	// Audit is passed to tools that require audit logging (run_command).
	// Required when a shell tool is registered; nil otherwise.
	Audit *security.AuditLogger
	// Routing selects per-iteration request tiering: "" or "single" (no
	// tiering), "phased" (strong on iteration 1 and after tool errors,
	// fast otherwise), or "local" (every request tier=local). Tiers only
	// take effect when Brain routes by Request.Tier (see
	// brain.TieredProvider); other providers ignore the field.
	Routing string
	// Reflexion (opt-in, ADR-014): when verification fails after the
	// model declares done, spend one text-only brain call on a
	// self-critique of the failure, feed the critique back, and
	// continue with a bounded repair budget instead of returning the
	// run as unverified. Requires a verifier that actually ran checks.
	Reflexion bool
	// ReflexionMax bounds reflection cycles per run (<=0 = 1 when
	// Reflexion is enabled).
	ReflexionMax int
	// ReflexionRepairIterations is the extra iteration budget granted
	// per reflection cycle (<=0 = MaxIterations).
	ReflexionRepairIterations int
	// ParallelTools bounds concurrent dispatch of one response's tool
	// calls (ADR-015). <=1 = sequential. Results are always reported
	// back in call order; calls touching the same file path are
	// serialized in call order.
	ParallelTools int
	OnEvent       EventFunc
}

func (a *Agent) emit(typ, msg string) {
	if a.OnEvent != nil {
		a.OnEvent(Event{Type: typ, Message: security.RedactSecrets(msg), At: time.Now().UTC()})
	}
}

// tierFor decides the routing tier for one iteration (ADR-013). It is a
// deliberately simple v1 heuristic: "phased" spends the strong tier on
// task interpretation (iteration 1) and on recovery after tool errors,
// where reasoning quality matters most, and the fast tier on routine
// continuations. "local" sends everything to the local profile. Any
// other value (including "") disables tiering.
func (a *Agent) tierFor(iter int, prevHadError bool) string {
	switch strings.ToLower(strings.TrimSpace(a.Routing)) {
	case "phased":
		if iter == 1 || prevHadError {
			return brain.TierStrong
		}
		return brain.TierFast
	case "local":
		return brain.TierLocal
	default:
		return ""
	}
}

func tierLabel(tier string) string {
	if tier == "" {
		return "default"
	}
	return tier
}

// addUsage accumulates provider-reported tokens on res and, when tier
// is non-empty, attributes them to that routing tier (ADR-013).
func (res *Result) addUsage(resp brain.Response, tier string) {
	res.InputTokens += resp.InputTokens
	res.OutputTokens += resp.OutputTokens
	if tier == "" {
		return
	}
	if res.TierStats == nil {
		res.TierStats = map[string]TierStat{}
	}
	st := res.TierStats[tier]
	st.Calls++
	st.InputTokens += resp.InputTokens
	st.OutputTokens += resp.OutputTokens
	res.TierStats[tier] = st
}

// reflectionTier picks the routing tier for a reflexion call: critique
// is planning-grade reasoning, so phased mode spends the strong tier;
// local mode stays local; single mode sends no tier.
func (a *Agent) reflectionTier() string {
	switch strings.ToLower(strings.TrimSpace(a.Routing)) {
	case "phased":
		return brain.TierStrong
	case "local":
		return brain.TierLocal
	default:
		return ""
	}
}

// reflexionBudget resolves the reflexion knobs to concrete bounds.
func (a *Agent) reflexionBudget() (maxCycles, repairIters int) {
	maxCycles = a.ReflexionMax
	if maxCycles <= 0 {
		maxCycles = 1
	}
	repairIters = a.ReflexionRepairIterations
	if repairIters <= 0 {
		repairIters = a.maxIter()
	}
	return maxCycles, repairIters
}

// checkRan reports whether any verification check actually ran (as
// opposed to every check skipping, which proves nothing — ADR-009).
func checkRan(r verify.Result) bool {
	for _, c := range r.Checked {
		if !strings.Contains(c, ":skipped") {
			return true
		}
	}
	return false
}

// runVerifier runs the configured verifier (if any), records the outcome
// on res, and reports whether a real check ran and failed — the
// reflexion trigger (ADR-014). Verifier errors and "nothing ran" are
// not failures worth reflecting on.
func (a *Agent) runVerifier(ctx context.Context, workspace string, res *Result) (verify.Result, bool) {
	if a.Verifier == nil {
		res.VerifyOutput = "no verifier configured; result is unverified"
		return verify.Result{}, false
	}
	vres, err := a.Verifier.Verify(ctx, workspace)
	if err != nil {
		res.VerifyOutput = fmt.Sprintf("verifier error: %v", err)
		a.emit("verify", res.VerifyOutput)
		return verify.Result{}, false
	}
	res.Verified = vres.OK
	res.VerifyOutput = vres.Output
	a.emit("verify", fmt.Sprintf("verified=%v: %s", vres.OK, truncate(vres.Output, 500)))
	return vres, !vres.OK && checkRan(vres)
}

// reflectionSystemPrompt frames the text-only critique call (ADR-014).
const reflectionSystemPrompt = `You are reflecting on a failed attempt by an autonomous coding agent. Independent verification (go build / go vet / go test) failed after the agent declared the task done.

Write a self-critique: the concrete root cause(s) of the failure and a specific repair plan — exact files, symbols, and changes. Check the usual suspects: missing or unused imports, wrong names/signatures, compile errors, failing test expectations, incomplete edits. Do not emit tool calls; the critique text only. Be concise and specific.`

// reflect makes one text-only brain call critiquing a failed attempt.
// Tool calls in the reply (if any) are ignored — the content is the
// critique. On success it also records the reflection in memory (best
// effort) and returns (text, true); a brain failure returns ("", false)
// and the caller finishes the run unverified rather than losing
// completed work.
func (a *Agent) reflect(ctx context.Context, task, finalAnswer string, vres verify.Result, res *Result) (string, bool) {
	tier := a.reflectionTier()
	a.emit("reflection_start", fmt.Sprintf("tier=%s", tierLabel(tier)))
	prompt := fmt.Sprintf("Original task:\n%s\n\nPrevious attempt's final summary:\n%s\n\nIndependent verification output:\n%s\n\nIdentify the root cause(s) and give the concrete repair plan.",
		task, truncate(finalAnswer, 1000), truncate(security.RedactSecrets(vres.Output), 4000))
	resp, err := a.Brain.Complete(ctx, brain.Request{
		System:   reflectionSystemPrompt,
		Messages: []brain.Message{{Role: brain.RoleUser, Content: prompt}},
		Tier:     tier,
	})
	if err != nil {
		a.emit("error", fmt.Sprintf("reflection call failed: %v", err))
		return "", false
	}
	if resp.Model != "" {
		res.Model = resp.Model
	}
	res.addUsage(resp, tier)
	text := strings.TrimSpace(resp.Content)
	if text == "" {
		text = "The critique call returned no text. Verification output:\n" + truncate(vres.Output, 1000)
	}
	a.emit("reflection", truncate(text, 500))
	if a.Memory != nil {
		ep := memory.Episode{
			ID:          memory.NewID(),
			Task:        task + " [reflection]",
			FinalAnswer: truncate(text, 2000),
			Verified:    false,
		}
		if err := a.Memory.Save(ctx, ep); err != nil {
			a.emit("error", fmt.Sprintf("reflection memory save failed: %v", err))
		}
	}
	return text, true
}

func (a *Agent) maxIter() int {
	if a.MaxIterations < 1 {
		return 8
	}
	return a.MaxIterations
}

// Run executes one task end-to-end. It always returns a Result describing
// how far it got, even on error, so callers can log/audit partial progress.
func (a *Agent) Run(ctx context.Context, task string) (Result, error) {
	task = strings.TrimSpace(task)
	res := Result{Task: task}
	if a.Brain == nil {
		return res, fmt.Errorf("agent: no brain provider configured")
	}
	if a.Jail == nil {
		return res, fmt.Errorf("agent: no workspace jail configured")
	}
	if task == "" {
		return res, fmt.Errorf("agent: empty task")
	}

	toolSpecs := []brain.ToolSpec(nil)
	tctxWorkspace := a.Jail.Root()
	if a.Tools != nil {
		toolSpecs = a.Tools.Specs()
	}

	repoMap := ""
	if a.RepoMapMaxRunes > 0 {
		repoMap = contextpack.BuildRepoMap(a.Jail.Root(), a.RepoMapMaxRunes)
	}

	messages := []brain.Message{
		{Role: brain.RoleUser, Content: a.taskMessage(ctx, task, repoMap)},
	}
	system := a.SystemPrompt
	if system == "" {
		system = DefaultSystemPrompt
	}
	maxRunes := a.MaxContextRunes
	if maxRunes <= 0 {
		maxRunes = contextpack.DefaultMaxRunes
	}
	finished := false
	prevHadError := false
	budget := a.maxIter()
	reflectionsUsed := 0
	maxReflections, repairIters := a.reflexionBudget()

	for iter := 1; iter <= budget; iter++ {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		res.Iterations = iter
		tier := a.tierFor(iter, prevHadError)
		a.emit("iteration_start", fmt.Sprintf("iteration %d/%d tier=%s", iter, budget, tierLabel(tier)))

		packed, dropped := contextpack.Pack(messages, maxRunes)
		if dropped > 0 {
			a.emit("context_trim", fmt.Sprintf("dropped %d oldest messages to fit context budget", dropped))
		}

		resp, err := a.Brain.Complete(ctx, brain.Request{
			System:   system,
			Messages: packed,
			Tools:    toolSpecs,
			Tier:     tier,
		})
		if err != nil {
			a.emit("error", err.Error())
			return res, fmt.Errorf("agent: brain call failed at iteration %d: %w", iter, err)
		}
		if resp.Model != "" {
			res.Model = resp.Model
		}
		res.addUsage(resp, tier)

		if len(resp.ToolCalls) == 0 {
			res.FinalAnswer = resp.Content
			a.emit("final", truncate(resp.Content, 500))
			// Verification is independent of the model's self-report
			// and gates "done" (ADR-014): on a real check failure,
			// with reflexion enabled, critique the attempt and keep
			// working on a bounded repair budget instead of
			// returning the run as unverified.
			vres, failedRan := a.runVerifier(ctx, tctxWorkspace, &res)
			if failedRan && a.Reflexion && reflectionsUsed < maxReflections {
				if text, ok := a.reflect(ctx, task, resp.Content, vres, &res); ok {
					reflectionsUsed++
					res.Reflections++
					res.ReflectionTexts = append(res.ReflectionTexts, truncate(text, 2000))
					messages = append(messages,
						brain.Message{Role: brain.RoleAssistant, Content: resp.Content},
						brain.Message{Role: brain.RoleUser, Content: fmt.Sprintf(
							"Independent verification FAILED:\n%s\n\nSelf-reflection on the failed attempt:\n%s\n\nFix the root cause(s) and continue with tool calls. When verified, summarize again.",
							truncate(vres.Output, 2000), text)})
					budget += repairIters
					prevHadError = true // repair iteration = recovery (strong tier when phased)
					continue
				}
			}
			finished = true
			break
		}

		// Record the assistant's tool requests, then dispatch them.
		// Tool errors become observations fed back to the model — they
		// are not fatal, because recovering from a bad call is core
		// agent work. Dispatch may run calls concurrently (ADR-015);
		// records and result messages are always in call order.
		messages = append(messages, brain.Message{
			Role:    brain.RoleAssistant,
			Content: resp.Content,
		})
		tctx := tools.ToolContext{
			Context:   ctx,
			Jail:      a.Jail,
			Workspace: tctxWorkspace,
			Audit:     a.Audit,
		}
		hadError := false
		for _, r := range a.dispatchBatch(tctx, resp.ToolCalls) {
			if r.hadError {
				hadError = true
			}
			res.ToolCalls = append(res.ToolCalls, r.rec)
			messages = append(messages, brain.Message{
				Role:       brain.RoleTool,
				Content:    r.observation,
				ToolCallID: r.callID,
			})
		}
		prevHadError = hadError
	}

	if !finished {
		// The model never produced a final answer within the budget.
		a.emit("error", ErrMaxIterations.Error())
		return res, ErrMaxIterations
	}

	// Verification already ran at the finish point above: it gates
	// "done" and reflexion, and its outcome is recorded on res.

	// Remember the episode (best effort: memory failure must not fail a run
	// that already produced and verified work, but it is reported in the log).
	if a.Memory != nil {
		ep := memory.Episode{
			ID:          memory.NewID(),
			Task:        task,
			FinalAnswer: res.FinalAnswer,
			ToolCalls:   len(res.ToolCalls),
			Verified:    res.Verified,
		}
		if err := a.Memory.Save(ctx, ep); err != nil {
			a.emit("error", fmt.Sprintf("memory save failed: %v", err))
		} else {
			res.EpisodeID = ep.ID
		}
	}
	return res, nil
}

func (a *Agent) taskMessage(ctx context.Context, task, repoMap string) string {
	var b strings.Builder
	b.WriteString(task)
	if repoMap != "" {
		b.WriteString("\n\n")
		b.WriteString(repoMap)
	}
	if a.Memory != nil {
		if eps, err := a.Memory.Recent(ctx, 3); err == nil && len(eps) > 0 {
			b.WriteString("\n\nRecent similar past runs (may be stale; verify against the current workspace):")
			for _, ep := range eps {
				fmt.Fprintf(&b, "\n- [%s] task=%q verified=%v tool_calls=%d", ep.CreatedAt.Format("2006-01-02"), truncate(ep.Task, 120), ep.Verified, ep.ToolCalls)
			}
		}
	}
	return b.String()
}

func truncate(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "…"
}

// MarshalResult renders a Result as indented JSON for CLI output.
func MarshalResult(r Result) (string, error) {
	data, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return "", err
	}
	return string(data), nil
}

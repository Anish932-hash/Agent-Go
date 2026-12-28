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
	OnEvent EventFunc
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

	for iter := 1; iter <= a.maxIter(); iter++ {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		res.Iterations = iter
		tier := a.tierFor(iter, prevHadError)
		a.emit("iteration_start", fmt.Sprintf("iteration %d/%d tier=%s", iter, a.maxIter(), tierLabel(tier)))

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
		res.Model = resp.Model
		res.InputTokens += resp.InputTokens
		res.OutputTokens += resp.OutputTokens
		if tier != "" {
			if res.TierStats == nil {
				res.TierStats = map[string]TierStat{}
			}
			st := res.TierStats[tier]
			st.Calls++
			st.InputTokens += resp.InputTokens
			st.OutputTokens += resp.OutputTokens
			res.TierStats[tier] = st
		}

		if len(resp.ToolCalls) == 0 {
			res.FinalAnswer = resp.Content
			finished = true
			a.emit("final", truncate(resp.Content, 500))
			break
		}

		// Record the assistant's tool requests, then dispatch each in order.
		// Tool errors become observations fed back to the model — they are
		// not fatal, because recovering from a bad call is core agent work.
		messages = append(messages, brain.Message{
			Role:    brain.RoleAssistant,
			Content: resp.Content,
		})
		hadError := false
		for _, call := range resp.ToolCalls {
			rec := ToolCallRecord{
				Name:      call.Name,
				Arguments: truncate(string(call.Arguments), 1000),
				StartedAt: time.Now().UTC(),
			}
			start := time.Now()
			var output string
			var callErr error
			if a.Tools == nil {
				callErr = fmt.Errorf("agent: no tools registered")
			} else {
				output, callErr = a.Tools.Dispatch(tools.ToolContext{
					Context:   ctx,
					Jail:      a.Jail,
					Workspace: tctxWorkspace,
					Audit:     a.Audit,
				}, call)
			}
			rec.DurationMs = time.Since(start).Milliseconds()
			a.emit("tool_call", fmt.Sprintf("%s %s", call.Name, truncate(string(call.Arguments), 300)))

			var observation string
			if callErr != nil {
				hadError = true
				rec.Error = security.RedactSecrets(callErr.Error())
				observation = fmt.Sprintf("ERROR calling %s: %s", call.Name, callErr.Error())
				a.emit("tool_result", observation)
			} else {
				rec.Result = truncate(output, 1000)
				observation = output
				a.emit("tool_result", truncate(output, 300))
			}
			res.ToolCalls = append(res.ToolCalls, rec)
			messages = append(messages, brain.Message{
				Role:       brain.RoleTool,
				Content:    observation,
				ToolCallID: call.ID,
			})
		}
		prevHadError = hadError
	}

	if !finished {
		// The model never produced a final answer within the budget.
		a.emit("error", ErrMaxIterations.Error())
		return res, ErrMaxIterations
	}

	// Verification is independent of the model's self-report.
	if a.Verifier != nil {
		vres, verr := a.Verifier.Verify(ctx, tctxWorkspace)
		if verr != nil {
			res.VerifyOutput = fmt.Sprintf("verifier error: %v", verr)
			a.emit("verify", res.VerifyOutput)
		} else {
			res.Verified = vres.OK
			res.VerifyOutput = vres.Output
			a.emit("verify", fmt.Sprintf("verified=%v: %s", vres.OK, truncate(vres.Output, 500)))
		}
	} else {
		res.VerifyOutput = "no verifier configured; result is unverified"
	}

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

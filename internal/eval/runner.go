package eval

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/anish932-hash/agent-go/internal/agent"
	"github.com/anish932-hash/agent-go/internal/brain"
	"github.com/anish932-hash/agent-go/internal/memory"
	"github.com/anish932-hash/agent-go/internal/security"
	"github.com/anish932-hash/agent-go/internal/tools"
	"github.com/anish932-hash/agent-go/internal/verify"
)

// Options controls a RunAll execution.
type Options struct {
	// ProviderFactory builds the brain for one task. Mock mode builds a
	// fresh scripted provider per task (see MockFactory); live mode can
	// return one shared provider.
	ProviderFactory func(task Task) (brain.Provider, error)
	// ProviderName and Model are recorded in the report for provenance
	// (e.g. "mock (scripted-oracle)" or the live model name). They are
	// labels supplied by the caller, never invented by the runner.
	ProviderName string
	Model        string
	// ShellEnabled allows tasks with RequiresShell to run (and registers
	// run_command for them, audited inside their temp workspace).
	ShellEnabled bool
	// ShellExtraAllowlist is passed through to the shell policy.
	ShellExtraAllowlist []string
	// MaxIterations bounds the agent loop per task (<=0 means 8).
	MaxIterations int
	// RepoMapMaxRunes is forwarded to the agent (0 disables repo map).
	RepoMapMaxRunes int
	// RoutingMode is forwarded to the agent ("", "single", "phased",
	// "local") for tier A/B measurement via TaskResult.TierStats.
	RoutingMode string
	// Reflexion enables verifier-gated self-critique + repair cycles
	// (ADR-014) for reflexion A/B measurement via TaskResult.Reflections.
	Reflexion                 bool
	ReflexionMax              int
	ReflexionRepairIterations int
	// ParallelTools bounds concurrent tool-call dispatch (ADR-015);
	// <=1 = sequential.
	ParallelTools int
	// TimeoutPerTask bounds one whole task episode (<=0 means 5m).
	TimeoutPerTask time.Duration
	// KeepWorkspaces retains temp workspaces after the run and records
	// their paths in the results (default: deleted).
	KeepWorkspaces bool
}

// ExpectationResult is the scored outcome of one expectation.
type ExpectationResult struct {
	Type   string   `json:"type"`
	Path   string   `json:"path,omitempty"`
	Argv   []string `json:"argv,omitempty"`
	Passed bool     `json:"passed"`
	Detail string   `json:"detail,omitempty"`
}

// TaskResult is the measured outcome of one task episode. Token counts and
// durations are copied from the agent/provider response; nothing is
// estimated or fabricated. Cost in currency is deliberately absent: the
// harness has no pricing table and will not invent one.
type TaskResult struct {
	TaskID       string              `json:"task_id"`
	Title        string              `json:"title,omitempty"`
	Passed       bool                `json:"passed"`
	Skipped      bool                `json:"skipped,omitempty"`
	SkipReason   string              `json:"skip_reason,omitempty"`
	Expectations []ExpectationResult `json:"expectations,omitempty"`
	Iterations   int                 `json:"iterations,omitempty"`
	ToolCalls    int                 `json:"tool_calls,omitempty"`
	Verified     bool                `json:"verified,omitempty"`
	VerifyOutput string              `json:"verify_output,omitempty"`
	InputTokens  int                 `json:"input_tokens,omitempty"`
	OutputTokens int                 `json:"output_tokens,omitempty"`
	DurationMs   int64               `json:"duration_ms"`
	// TierStats is per-tier measured usage copied from the agent result
	// (empty in single-provider mode) — the routing A/B surface.
	TierStats map[string]agent.TierStat `json:"tier_stats,omitempty"`
	// Reflections counts verifier-gated self-critique cycles spent on
	// this task (ADR-014) — the reflexion A/B surface.
	Reflections int    `json:"reflections,omitempty"`
	FinalAnswer string `json:"final_answer,omitempty"`
	SetupError  string `json:"setup_error,omitempty"`
	RunError    string `json:"run_error,omitempty"`
	Workspace   string `json:"workspace,omitempty"`
}

// Summary aggregates a Report. PassRateRun is passed/(passed+failed),
// ignoring skips; it is 0 when nothing ran.
type Summary struct {
	Total        int   `json:"total"`
	Passed       int   `json:"passed"`
	Failed       int   `json:"failed"`
	Skipped      int   `json:"skipped"`
	InputTokens  int   `json:"input_tokens"`
	OutputTokens int   `json:"output_tokens"`
	DurationMs   int64 `json:"duration_ms"`
}

// PassRate returns passed/(passed+failed) as a fraction in [0,1].
func (s Summary) PassRate() float64 {
	ran := s.Passed + s.Failed
	if ran == 0 {
		return 0
	}
	return float64(s.Passed) / float64(ran)
}

// Report is the full result of a RunAll.
type Report struct {
	StartedAt    time.Time    `json:"started_at"`
	ProviderName string       `json:"provider,omitempty"`
	Model        string       `json:"model,omitempty"`
	ShellEnabled bool         `json:"shell_enabled"`
	Results      []TaskResult `json:"results"`
	Summary      Summary      `json:"summary"`
}

// RunAll executes tasks sequentially (deterministic order = input order),
// each in a fresh temp workspace. One task's failure never aborts the
// suite; it is recorded in that task's result.
func RunAll(ctx context.Context, tasks []Task, opts Options) Report {
	rep := Report{
		StartedAt:    time.Now().UTC(),
		ProviderName: opts.ProviderName,
		Model:        opts.Model,
		ShellEnabled: opts.ShellEnabled,
		Results:      []TaskResult{},
	}
	for _, task := range tasks {
		rep.Results = append(rep.Results, runOne(ctx, task, opts))
	}
	for _, r := range rep.Results {
		rep.Summary.Total++
		switch {
		case r.Skipped:
			rep.Summary.Skipped++
		case r.Passed:
			rep.Summary.Passed++
		default:
			rep.Summary.Failed++
		}
		rep.Summary.InputTokens += r.InputTokens
		rep.Summary.OutputTokens += r.OutputTokens
		rep.Summary.DurationMs += r.DurationMs
	}
	return rep
}

// MockFactory returns a ProviderFactory that builds a fresh scripted
// MockProvider per task from its Script — the deterministic
// scripted-oracle mode. It measures harness wiring, not model quality.
func MockFactory() func(task Task) (brain.Provider, error) {
	return func(task Task) (brain.Provider, error) {
		if len(task.Script) == 0 {
			return nil, fmt.Errorf("eval: task %q has no script (mock mode requires a scripted-oracle response sequence)", task.ID)
		}
		resps := make([]brain.Response, len(task.Script))
		for i, step := range task.Script {
			r := brain.Response{Content: step.Content, FinishReason: "stop"}
			for j, tc := range step.ToolCalls {
				r.ToolCalls = append(r.ToolCalls, brain.ToolCall{
					ID:        fmt.Sprintf("call_eval_%d_%d", i, j),
					Name:      tc.Name,
					Arguments: append([]byte(nil), tc.Arguments...),
				})
			}
			if len(r.ToolCalls) > 0 {
				r.FinishReason = "tool_calls"
			}
			resps[i] = r
		}
		return brain.NewMockProvider(resps...), nil
	}
}

func runOne(ctx context.Context, task Task, opts Options) (res TaskResult) {
	res = TaskResult{TaskID: task.ID, Title: task.Title}
	start := time.Now()
	defer func() {
		res.DurationMs = time.Since(start).Milliseconds()
		if r := recover(); r != nil {
			// A panicking task must fail loudly in its own result, not
			// abort the whole suite.
			res.Passed = false
			res.Skipped = false
			res.RunError = fmt.Sprintf("panic during task run: %v", r)
		}
	}()

	if opts.ProviderFactory == nil {
		res.RunError = "no provider factory configured"
		return res
	}
	if task.RequiresShell && !opts.ShellEnabled {
		res.Skipped = true
		res.SkipReason = "task requires shell (run with --shell / shell_enabled)"
		return res
	}

	wsRoot, err := os.MkdirTemp("", "agent-go-eval-"+sanitizeID(task.ID)+"-*")
	if err != nil {
		res.SetupError = err.Error()
		return res
	}
	if opts.KeepWorkspaces {
		res.Workspace = wsRoot
	} else {
		defer os.RemoveAll(wsRoot)
	}

	jail, err := security.NewJail(wsRoot)
	if err != nil {
		res.SetupError = err.Error()
		return res
	}
	for rel, content := range task.Setup {
		abs, err := jail.Resolve(rel)
		if err != nil {
			res.SetupError = fmt.Sprintf("setup path %q: %v", rel, err)
			return res
		}
		if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
			res.SetupError = fmt.Sprintf("setup path %q: %v", rel, err)
			return res
		}
		if err := os.WriteFile(abs, []byte(content), 0o644); err != nil {
			res.SetupError = fmt.Sprintf("setup path %q: %v", rel, err)
			return res
		}
	}

	provider, err := opts.ProviderFactory(task)
	if err != nil {
		res.RunError = err.Error()
		return res
	}

	reg := tools.DefaultRegistry()
	var auditLog *security.AuditLogger
	if task.RequiresShell {
		auditLog = security.NewAuditLogger(filepath.Join(jail.Root(), ".agent-data", "audit.jsonl"))
		reg.MustRegister(tools.RunCommandTool{Policy: tools.ShellPolicy{
			Enabled:        true,
			ExtraAllowlist: opts.ShellExtraAllowlist,
		}})
	}

	timeout := opts.TimeoutPerTask
	if timeout <= 0 {
		timeout = 5 * time.Minute
	}
	taskCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	a := &agent.Agent{
		Brain:                     brain.NewGateway(provider),
		Tools:                     reg,
		Jail:                      jail,
		Memory:                    memory.NewMemStore(),
		Verifier:                  verify.DefaultChain(),
		MaxIterations:             opts.MaxIterations,
		RepoMapMaxRunes:           opts.RepoMapMaxRunes,
		Routing:                   opts.RoutingMode,
		Reflexion:                 opts.Reflexion,
		ReflexionMax:              opts.ReflexionMax,
		ReflexionRepairIterations: opts.ReflexionRepairIterations,
		ParallelTools:             opts.ParallelTools,
		Audit:                     auditLog,
	}
	agentRes, runErr := a.Run(taskCtx, task.Prompt)
	res.Iterations = agentRes.Iterations
	res.ToolCalls = len(agentRes.ToolCalls)
	res.Verified = agentRes.Verified
	res.VerifyOutput = truncateRunes(agentRes.VerifyOutput, 1000)
	res.InputTokens = agentRes.InputTokens
	res.OutputTokens = agentRes.OutputTokens
	res.FinalAnswer = truncateRunes(agentRes.FinalAnswer, 1000)
	res.TierStats = agentRes.TierStats
	res.Reflections = agentRes.Reflections
	if runErr != nil {
		res.RunError = runErr.Error()
	}

	// Expectations are scored host-side with a fresh context: the task
	// budget may be exhausted, but scoring must still happen (and fail
	// honestly) rather than being skipped.
	expCtx, expCancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Minute)
	defer expCancel()
	res.Expectations = evaluateExpectations(expCtx, task.Expect, jail)

	passed := runErr == nil && res.SetupError == "" && len(res.Expectations) > 0
	for _, e := range res.Expectations {
		if !e.Passed {
			passed = false
		}
	}
	res.Passed = passed
	return res
}

func sanitizeID(id string) string {
	var b strings.Builder
	for _, r := range id {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteRune('-')
		}
	}
	s := b.String()
	if s == "" {
		return "task"
	}
	return s
}

func evaluateExpectations(ctx context.Context, expects []Expectation, jail *security.Jail) []ExpectationResult {
	out := make([]ExpectationResult, 0, len(expects))
	for _, exp := range expects {
		er := ExpectationResult{Type: exp.Type, Path: exp.Path, Argv: exp.Argv}
		switch exp.Type {
		case ExpectFileExists:
			abs, err := jail.Resolve(exp.Path)
			if err != nil {
				er.Detail = err.Error()
			} else if info, err := os.Stat(abs); err != nil {
				er.Detail = fmt.Sprintf("file %s: %v", exp.Path, err)
			} else if info.IsDir() {
				er.Detail = fmt.Sprintf("%s is a directory, not a file", exp.Path)
			} else {
				er.Passed = true
				er.Detail = "exists"
			}
		case ExpectFileContains, ExpectFileNotContains:
			abs, err := jail.Resolve(exp.Path)
			if err != nil {
				er.Detail = err.Error()
				break
			}
			data, err := os.ReadFile(abs) //nolint:gosec // jail-resolved path
			if err != nil {
				er.Detail = fmt.Sprintf("read %s: %v", exp.Path, err)
				break
			}
			found := strings.Contains(string(data), exp.Contains)
			if exp.Type == ExpectFileContains {
				er.Passed = found
				er.Detail = fmt.Sprintf("contains %q: %v", exp.Contains, found)
			} else {
				er.Passed = !found
				er.Detail = fmt.Sprintf("does not contain %q: %v", exp.Contains, !found)
			}
		case ExpectCommand:
			er.Passed, er.Detail = runExpectationCommand(ctx, jail.Root(), exp.Argv)
		default:
			er.Detail = fmt.Sprintf("unknown expectation type %q", exp.Type)
		}
		out = append(out, er)
	}
	return out
}

func runExpectationCommand(ctx context.Context, workspace string, argv []string) (bool, string) {
	if len(argv) == 0 {
		return false, "command expectation has empty argv"
	}
	runCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(runCtx, argv[0], argv[1:]...)
	cmd.Dir = workspace
	cmd.Stdin = nil
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	// Same offline discipline as the verifier: scoring must never fetch.
	cmd.Env = append(os.Environ(), "GOTOOLCHAIN=local", "GOPROXY=off", "GOFLAGS=-mod=readonly")
	err := cmd.Run()
	tail := truncateRunes(strings.TrimSpace(buf.String()), 500)
	if err != nil {
		return false, fmt.Sprintf("%v (exit/output tail: %s)", err, tail)
	}
	if tail == "" {
		return true, "exit 0"
	}
	return true, "exit 0; output tail: " + tail
}

func truncateRunes(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "…"
}

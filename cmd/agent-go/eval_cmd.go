package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/anish932-hash/agent-go/internal/brain"
	"github.com/anish932-hash/agent-go/internal/eval"
)

// cmdEval runs the held-out task harness (Phase 4, ADR-012).
//
// Exit code: 0 only when at least one task ran and none failed; 1 when
// tasks failed, nothing passed (e.g. everything skipped), or no tasks
// matched; 2 on flag errors. Skipped tasks (shell required but disabled)
// are reported distinctly and never counted as passes.
func cmdEval(args []string) int {
	fs := flag.NewFlagSet("eval", flag.ContinueOnError)
	cfgPath := fs.String("config", "", "path to config JSON (default: env/defaults)")
	providerFlag := fs.String("provider", "", "override provider: mock or openai")
	modelFlag := fs.String("model", "", "override model name")
	tasksFlag := fs.String("tasks", "", "path to tasks JSON (default: built-in held-out set)")
	filterFlag := fs.String("filter", "", "only run tasks whose id/title contains this substring (case-insensitive)")
	jsonOutFlag := fs.String("json-out", "", "write the full JSON report to this file")
	timeoutFlag := fs.Duration("timeout", 5*time.Minute, "per-task timeout")
	maxIterFlag := fs.Int("max-iterations", 0, "override max agent iterations per task")
	shellFlag := fs.Bool("shell", false, "enable shell for tasks that require it (audited run_command)")
	shellAllowFlag := fs.String("shell-allowlist", "", "comma-separated extra programs for run_command")
	routingFlag := fs.String("routing", "", "provider routing: single|phased|local (ADR-013)")
	fastModelFlag := fs.String("fast-model", "", "fast-tier model (phased routing)")
	strongModelFlag := fs.String("strong-model", "", "strong-tier model (phased routing)")
	localModelFlag := fs.String("local-model", "", "local-tier model (local routing; also available as a tier in phased mode)")
	localBaseFlag := fs.String("local-base-url", "", "local-tier base URL (default: provider base URL)")
	reflexionFlag := fs.Bool("reflexion", false, "enable verifier-gated self-critique + repair cycles (ADR-014)")
	parallelFlag := fs.Int("parallel-tools", -1, "max concurrent tool calls per response (0/1 = sequential; ADR-015)")
	repoMapFlag := fs.Int("repo-map-runes", -1, "override repo-map budget (-1 = config, 0 = disabled)")
	keepFlag := fs.Bool("keep-workspaces", false, "keep per-task temp workspaces and report their paths")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	cfg, err := loadConfig(*cfgPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "eval: %v\n", err)
		return 1
	}
	if *providerFlag != "" {
		cfg.Provider = *providerFlag
	}
	if *modelFlag != "" {
		cfg.Model = *modelFlag
	}
	if *maxIterFlag > 0 {
		cfg.MaxIterations = *maxIterFlag
	}
	if *shellFlag {
		cfg.ShellEnabled = true
	}
	for _, name := range strings.Split(*shellAllowFlag, ",") {
		if n := strings.TrimSpace(name); n != "" {
			cfg.ShellAllowlist = append(cfg.ShellAllowlist, n)
		}
	}
	applyRoutingOverrides(&cfg, *routingFlag, *fastModelFlag, *strongModelFlag, *localModelFlag, *localBaseFlag)
	if *reflexionFlag {
		cfg.ReflexionEnabled = true
	}
	if *parallelFlag >= 0 {
		cfg.ParallelTools = *parallelFlag
	}
	if *repoMapFlag >= 0 {
		cfg.RepoMapMaxRunes = *repoMapFlag
	}
	if err := cfg.Validate(); err != nil {
		fmt.Fprintf(os.Stderr, "eval: %v\n", err)
		return 1
	}

	var tasks []eval.Task
	if *tasksFlag != "" {
		data, err := os.ReadFile(*tasksFlag)
		if err != nil {
			fmt.Fprintf(os.Stderr, "eval: read tasks: %v\n", err)
			return 1
		}
		tasks, err = eval.ParseTasks(data)
		if err != nil {
			fmt.Fprintf(os.Stderr, "eval: %v\n", err)
			return 1
		}
	} else {
		var err error
		tasks, err = eval.LoadEmbedded()
		if err != nil {
			fmt.Fprintf(os.Stderr, "eval: %v\n", err)
			return 1
		}
	}
	if *filterFlag != "" {
		needle := strings.ToLower(*filterFlag)
		filtered := make([]eval.Task, 0, len(tasks))
		for _, t := range tasks {
			if strings.Contains(strings.ToLower(t.ID+" "+t.Title), needle) {
				filtered = append(filtered, t)
			}
		}
		tasks = filtered
	}
	if len(tasks) == 0 {
		fmt.Fprintf(os.Stderr, "eval: no tasks matched (filter %q)\n", *filterFlag)
		return 1
	}

	var factory func(eval.Task) (brain.Provider, error)
	providerName, modelLabel := "", ""
	switch cfg.NormalizedProvider() {
	case "mock":
		factory = eval.MockFactory()
		providerName = "mock (scripted-oracle)"
		modelLabel = "mock"
		fmt.Fprintln(os.Stderr, "eval: mock provider — scripted-oracle mode: measures harness wiring (loop/tools/verifier), NOT model quality")
	case "openai":
		if cfg.Model == "" {
			fmt.Fprintln(os.Stderr, "eval: openai provider requires a model (set --model, AGENT_GO_MODEL, or config model)")
			return 1
		}
		routed, err := buildOpenAIBrain(cfg)
		if err != nil {
			fmt.Fprintf(os.Stderr, "eval: %v\n", err)
			return 1
		}
		factory = func(eval.Task) (brain.Provider, error) { return routed, nil }
		providerName = "openai-compatible"
		modelLabel = cfg.Model
	default:
		fmt.Fprintf(os.Stderr, "eval: unknown provider %q\n", cfg.Provider)
		return 1
	}

	report := eval.RunAll(context.Background(), tasks, eval.Options{
		ProviderFactory:           factory,
		ProviderName:              providerName,
		Model:                     modelLabel,
		ShellEnabled:              cfg.ShellEnabled,
		ShellExtraAllowlist:       cfg.ShellAllowlist,
		MaxIterations:             cfg.MaxIterations,
		RepoMapMaxRunes:           cfg.RepoMapMaxRunes,
		RoutingMode:               cfg.NormalizedRouting(),
		Reflexion:                 cfg.ReflexionEnabled,
		ReflexionMax:              cfg.ReflexionMax,
		ReflexionRepairIterations: cfg.ReflexionRepairIterations,
		ParallelTools:             cfg.ParallelTools,
		TimeoutPerTask:            *timeoutFlag,
		KeepWorkspaces:            *keepFlag,
	})

	fmt.Printf("provider=%s model=%s shell=%v tasks=%d\n\n", providerName, modelLabel, report.ShellEnabled, len(tasks))
	for _, r := range report.Results {
		status := "PASS"
		switch {
		case r.Skipped:
			status = "SKIP"
		case !r.Passed:
			status = "FAIL"
		}
		fmt.Printf("%-28s %-5s iter=%d tools=%d tokens=%d+%d dur=%s verified=%v\n",
			r.TaskID, status, r.Iterations, r.ToolCalls, r.InputTokens, r.OutputTokens,
			(time.Duration(r.DurationMs) * time.Millisecond).Round(time.Millisecond), r.Verified)
		if r.Skipped {
			fmt.Printf("    skipped: %s\n", r.SkipReason)
		}
		if r.SetupError != "" {
			fmt.Printf("    setup error: %s\n", r.SetupError)
		}
		if r.RunError != "" {
			fmt.Printf("    run error: %s\n", r.RunError)
		}
		for _, e := range r.Expectations {
			if !e.Passed {
				what := e.Type
				if e.Path != "" {
					what += " " + e.Path
				}
				if len(e.Argv) > 0 {
					what += " [" + strings.Join(e.Argv, " ") + "]"
				}
				fmt.Printf("    FAIL %s: %s\n", what, e.Detail)
			}
		}
		if r.Workspace != "" {
			fmt.Printf("    workspace kept: %s\n", r.Workspace)
		}
	}

	s := report.Summary
	fmt.Printf("\nSummary: %d passed, %d failed, %d skipped (%d total; pass rate over run tasks: %.0f%%)\n",
		s.Passed, s.Failed, s.Skipped, s.Total, s.PassRate()*100)
	tierCalls := map[string]int{}
	tierIn, tierOut := map[string]int{}, map[string]int{}
	for _, r := range report.Results {
		for tier, st := range r.TierStats {
			tierCalls[tier] += st.Calls
			tierIn[tier] += st.InputTokens
			tierOut[tier] += st.OutputTokens
		}
	}
	printReflections(report)
	if len(tierCalls) > 0 {
		tiers := make([]string, 0, len(tierCalls))
		for t := range tierCalls {
			tiers = append(tiers, t)
		}
		sort.Strings(tiers)
		parts := make([]string, 0, len(tiers))
		for _, t := range tiers {
			parts = append(parts, fmt.Sprintf("%s: %d calls, %d+%d tok", t, tierCalls[t], tierIn[t], tierOut[t]))
		}
		fmt.Printf("Tier usage: %s\n", strings.Join(parts, "; "))
	}
	fmt.Printf("Tokens: %d in / %d out   Duration: %s\n",
		s.InputTokens, s.OutputTokens, (time.Duration(s.DurationMs) * time.Millisecond).Round(time.Millisecond))

	if *jsonOutFlag != "" {
		data, err := json.MarshalIndent(report, "", "  ")
		if err != nil {
			fmt.Fprintf(os.Stderr, "eval: marshal report: %v\n", err)
			return 1
		}
		if err := os.WriteFile(*jsonOutFlag, data, 0o644); err != nil {
			fmt.Fprintf(os.Stderr, "eval: write report: %v\n", err)
			return 1
		}
		fmt.Printf("Report written to %s\n", *jsonOutFlag)
	}

	if s.Failed > 0 || s.Passed == 0 {
		return 1
	}
	return 0
}

// printReflections reports total verifier-gated self-critique cycles
// (ADR-014) when any task spent one — the reflexion A/B surface.
func printReflections(report eval.Report) {
	total := 0
	for _, r := range report.Results {
		total += r.Reflections
	}
	if total > 0 {
		fmt.Printf("Reflections: %d (verifier-gated self-critique cycle(s); see per-task reflections in --json-out)\n", total)
	}
}

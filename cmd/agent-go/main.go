// Command agent-go is the Agent-Go CLI.
//
// Subcommands:
//
//	agent-go version                 print build/version info
//	agent-go providers               list configured brain providers
//	agent-go doctor [--config F]     check config, workspace, toolchain
//	agent-go run --task "..." [...]  run one agent task end-to-end
//
// The agent itself never reads secrets from flags (they would leak into
// shell history/process lists); API keys come from the environment.
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/anish932-hash/agent-go/internal/agent"
	"github.com/anish932-hash/agent-go/internal/brain"
	"github.com/anish932-hash/agent-go/internal/config"
	"github.com/anish932-hash/agent-go/internal/memory"
	"github.com/anish932-hash/agent-go/internal/security"
	"github.com/anish932-hash/agent-go/internal/tools"
	"github.com/anish932-hash/agent-go/internal/verify"
)

var (
	version = "dev"
	commit  = "unknown"
	date    = "unknown"
)

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	if len(args) == 0 {
		usage()
		return 2
	}
	switch args[0] {
	case "version", "--version", "-version":
		fmt.Printf("agent-go %s (commit %s, built %s)\n", version, commit, date)
		return 0
	case "providers":
		return cmdProviders(args[1:])
	case "doctor":
		return cmdDoctor(args[1:])
	case "run":
		return cmdRun(args[1:])
	case "eval":
		return cmdEval(args[1:])
	case "help", "-h", "--help":
		usage()
		return 0
	default:
		fmt.Fprintf(os.Stderr, "agent-go: unknown command %q\n\n", args[0])
		usage()
		return 2
	}
}

func usage() {
	fmt.Fprint(os.Stderr, `agent-go — model-independent autonomous development agent

Usage:
  agent-go version
  agent-go providers
  agent-go doctor [--config agent.json]
  agent-go eval [--provider mock|openai] [--tasks FILE] [--filter SUBSTR]
                      [--shell] [--json-out FILE]
  agent-go run --task "..." [--config agent.json] [--provider mock|openai]
                      [--model NAME] [--workspace DIR] [--max-iterations N]
                      [--memory-path PATH] [--shell] [--shell-allowlist LIST]
                      [--json] [--timeout 10m]

Environment:
  AGENT_GO_PROVIDER, AGENT_GO_MODEL, AGENT_GO_BASE_URL, AGENT_GO_WORKSPACE,
  AGENT_GO_MAX_ITERATIONS, AGENT_GO_MEMORY_PATH,
  AGENT_GO_REQUEST_TIMEOUT_SECONDS, AGENT_GO_REPO_MAP_MAX_RUNES,
  AGENT_GO_SHELL_ENABLED, AGENT_GO_SHELL_ALLOWLIST, AGENT_GO_SHELL_TIMEOUT_SECONDS,
  AGENT_GO_SHELL_AUDIT_PATH, AGENT_GO_API_KEY (or OPENAI_API_KEY)

Examples:
  agent-go run --provider mock --task "say hello"
  AGENT_GO_API_KEY=... AGENT_GO_MODEL=gpt-4o-mini \
    agent-go run --provider openai --task "add a README section describing X"
`)
}

func loadConfig(path string) (config.Config, error) {
	cfg, err := config.Load(path)
	if err != nil {
		return cfg, err
	}
	// A relative workspace is relative to the CWD, which is what users expect.
	if abs, err := filepath.Abs(cfg.Workspace); err == nil {
		cfg.Workspace = abs
	}
	return cfg, cfg.Validate()
}

func cmdProviders(args []string) int {
	fs := flag.NewFlagSet("providers", flag.ContinueOnError)
	cfgPath := fs.String("config", "", "path to config JSON (default: env/defaults)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	cfg, err := loadConfig(*cfgPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "providers: %v\n", err)
		return 1
	}
	fmt.Println("configured providers:")
	fmt.Printf("  mock               deterministic scripted brain (tests/demos, no network)\n")
	fmt.Printf("  openai-compatible  Chat Completions API at %s (model %q)%s\n",
		cfg.BaseURL, cfg.Model, keyStatus())
	fmt.Printf("active provider: %s\n", cfg.NormalizedProvider())
	return 0
}

func keyStatus() string {
	if config.APIKey() != "" {
		return " [API key present in environment]"
	}
	return " [no API key in environment — set AGENT_GO_API_KEY or OPENAI_API_KEY]"
}

func cmdDoctor(args []string) int {
	fs := flag.NewFlagSet("doctor", flag.ContinueOnError)
	cfgPath := fs.String("config", "", "path to config JSON (default: env/defaults)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	cfg, err := loadConfig(*cfgPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "doctor: %v\n", err)
		return 1
	}
	fmt.Printf("agent-go %s (commit %s)\n", version, commit)
	fmt.Printf("provider:        %s\n", cfg.NormalizedProvider())
	fmt.Printf("model:           %q\n", cfg.Model)
	fmt.Printf("base_url:        %s\n", cfg.BaseURL)
	fmt.Printf("workspace:       %s\n", cfg.Workspace)
	fmt.Printf("max_iterations:  %d\n", cfg.MaxIterations)
	fmt.Printf("memory_path:     %q\n", cfg.MemoryPath)
	fmt.Printf("memory backend:  %s\n", memory.BackendName(cfg.MemoryPath))
	fmt.Printf("repo_map_runes:  %d\n", cfg.RepoMapMaxRunes)
	fmt.Printf("shell tool:      enabled=%v allowlist=%q timeout=%ds audit=%q\n", cfg.ShellEnabled, cfg.ShellAllowlist, cfg.ShellTimeoutSeconds, cfg.ShellAuditPath)
	fmt.Printf("api_key:         %s\n", keyStatus())

	ok := true
	if _, err := security.NewJail(cfg.Workspace); err != nil {
		fmt.Printf("workspace jail:  FAIL (%v)\n", err)
		ok = false
	} else {
		fmt.Println("workspace jail:  OK")
	}
	if goBin, err := exec.LookPath("go"); err == nil {
		out, _ := exec.Command(goBin, "version").Output()
		fmt.Printf("go toolchain:    OK (%s at %s)\n", strings.TrimSpace(string(out)), goBin)
	} else {
		fmt.Println("go toolchain:    not found on PATH (needed for in-workspace builds)")
	}
	if !ok {
		return 1
	}
	return 0
}

// buildRegistry wires the tool registry: file tools always; the audited
// run_command shell tool only when shell_enabled (ADR-011).
func buildRegistry(cfg config.Config) (*tools.Registry, error) {
	reg := tools.DefaultRegistry()
	if !cfg.ShellEnabled {
		return reg, nil
	}
	tool := tools.RunCommandTool{Policy: tools.ShellPolicy{
		Enabled:        true,
		ExtraAllowlist: cfg.ShellAllowlist,
		TimeoutSeconds: cfg.ShellTimeoutSeconds,
	}}
	if err := reg.Register(tool); err != nil {
		return nil, err
	}
	return reg, nil
}

// openAuditLogger returns the run_command audit logger (workspace-relative
// audit paths resolve under the workspace), or nil when the shell tool is
// disabled.
func openAuditLogger(cfg config.Config, jail *security.Jail) *security.AuditLogger {
	if !cfg.ShellEnabled {
		return nil
	}
	p := cfg.ShellAuditPath
	if !filepath.IsAbs(p) {
		p = filepath.Join(jail.Root(), p)
	}
	return security.NewAuditLogger(p)
}

func cmdRun(args []string) int {
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	cfgPath := fs.String("config", "", "path to config JSON (default: env/defaults)")
	providerFlag := fs.String("provider", "", "override provider: mock or openai")
	modelFlag := fs.String("model", "", "override model name")
	workspaceFlag := fs.String("workspace", "", "override workspace directory")
	taskFlag := fs.String("task", "", "task for the agent (required)")
	maxIterFlag := fs.Int("max-iterations", 0, "override max agent iterations")
	memoryFlag := fs.String("memory-path", "", "override memory path (.json = JSON file, .db/.sqlite = SQLite)")
	shellFlag := fs.Bool("shell", false, "enable the audited, allowlisted run_command tool (ADR-011)")
	shellAllowFlag := fs.String("shell-allowlist", "", "comma-separated extra programs for run_command, e.g. make,echo")
	jsonFlag := fs.Bool("json", false, "print the structured result as JSON")
	timeoutFlag := fs.Duration("timeout", 10*time.Minute, "overall run timeout")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	task := strings.TrimSpace(*taskFlag)
	if task == "" && fs.NArg() > 0 {
		task = strings.TrimSpace(strings.Join(fs.Args(), " "))
	}
	if task == "" {
		fmt.Fprintln(os.Stderr, "run: --task is required")
		return 2
	}

	cfg, err := loadConfig(*cfgPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "run: %v\n", err)
		return 1
	}
	if *providerFlag != "" {
		cfg.Provider = *providerFlag
	}
	if *modelFlag != "" {
		cfg.Model = *modelFlag
	}
	if *workspaceFlag != "" {
		abs, err := filepath.Abs(*workspaceFlag)
		if err != nil {
			fmt.Fprintf(os.Stderr, "run: workspace: %v\n", err)
			return 1
		}
		cfg.Workspace = abs
	}
	if *maxIterFlag > 0 {
		cfg.MaxIterations = *maxIterFlag
	}
	if *memoryFlag != "" {
		cfg.MemoryPath = *memoryFlag
	}
	if *shellFlag {
		cfg.ShellEnabled = true
	}
	for _, name := range strings.Split(*shellAllowFlag, ",") {
		if n := strings.TrimSpace(name); n != "" {
			cfg.ShellAllowlist = append(cfg.ShellAllowlist, n)
		}
	}
	if err := cfg.Validate(); err != nil {
		fmt.Fprintf(os.Stderr, "run: %v\n", err)
		return 1
	}

	jail, err := security.NewJail(cfg.Workspace)
	if err != nil {
		fmt.Fprintf(os.Stderr, "run: %v\n", err)
		return 1
	}

	var provider brain.Provider
	switch cfg.NormalizedProvider() {
	case "mock":
		// Deterministic demo brain: answers once, uses no tools. Tests and
		// wiring can inject a scripted mock via the library API instead.
		provider = brain.NewMockEcho(fmt.Sprintf("mock provider acknowledged task: %s", task))
	case "openai":
		provider = brain.NewOpenAICompatibleProvider(cfg.BaseURL, config.APIKey(), cfg.Model)
	default:
		fmt.Fprintf(os.Stderr, "run: unknown provider %q\n", cfg.Provider)
		return 1
	}

	gw := brain.NewGateway(provider)
	gw.Timeout = time.Duration(cfg.RequestTimeoutSeconds) * time.Second

	var mem memory.Store = memory.NewMemStore()
	if cfg.MemoryPath != "" {
		s, err := memory.Open(cfg.MemoryPath)
		if err != nil {
			fmt.Fprintf(os.Stderr, "run: open memory store (%s): %v\n", memory.BackendName(cfg.MemoryPath), err)
			return 1
		}
		mem = s
		if closer, ok := s.(io.Closer); ok {
			defer closer.Close()
		}
	}

	registry, err := buildRegistry(cfg)
	if err != nil {
		fmt.Fprintf(os.Stderr, "run: %v\n", err)
		return 1
	}

	a := &agent.Agent{
		Brain:           gw,
		Tools:           registry,
		Jail:            jail,
		Audit:           openAuditLogger(cfg, jail),
		RepoMapMaxRunes: cfg.RepoMapMaxRunes,
		Memory:          mem,
		Verifier:        verify.DefaultChain(),
		MaxIterations:   cfg.MaxIterations,
		OnEvent: func(ev agent.Event) {
			if !*jsonFlag {
				fmt.Fprintf(os.Stderr, "[%s] %s: %s\n", ev.At.Format("15:04:05"), ev.Type, ev.Message)
			}
		},
	}

	ctx, cancel := context.WithTimeout(context.Background(), *timeoutFlag)
	defer cancel()

	res, err := a.Run(ctx, task)
	if *jsonFlag {
		out, merr := agent.MarshalResult(res)
		if merr == nil {
			fmt.Println(out)
		}
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "run failed: %v\n", err)
		if !*jsonFlag {
			fmt.Fprintf(os.Stderr, "partial result: iterations=%d tool_calls=%d verified=%v\n",
				res.Iterations, len(res.ToolCalls), res.Verified)
		}
		return 1
	}
	if !*jsonFlag {
		fmt.Println()
		fmt.Println("=== final answer ===")
		fmt.Println(res.FinalAnswer)
		fmt.Println("=== verification ===")
		fmt.Printf("verified: %v\n", res.Verified)
		if res.VerifyOutput != "" {
			fmt.Println(res.VerifyOutput)
		}
		fmt.Printf("iterations: %d, tool calls: %d, model: %s\n", res.Iterations, len(res.ToolCalls), res.Model)
	}
	return 0
}

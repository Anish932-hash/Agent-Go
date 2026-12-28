// Package config loads Agent-Go configuration from an optional JSON file
// plus environment overrides.
//
// Secrets are never part of this config: API keys are read from the
// environment at call time (see APIKey) so they cannot be committed or
// echoed back in a config dump.
package config

import (
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
)

// Config is the runtime configuration for a single agent run.
type Config struct {
	// Provider selects the brain provider: "mock" or "openai".
	Provider string `json:"provider"`
	// Model is the provider model name (empty = provider default).
	Model string `json:"model"`
	// BaseURL is the API base for OpenAI-compatible providers.
	BaseURL string `json:"base_url"`
	// Workspace is the directory tools are jailed to.
	Workspace string `json:"workspace"`
	// MaxIterations bounds the agent loop (runaway-loop guard).
	MaxIterations int `json:"max_iterations"`
	// RequestTimeoutSeconds bounds a single provider call.
	RequestTimeoutSeconds int `json:"request_timeout_seconds"`
	// MemoryPath is where episodic memory is persisted ("" = in-memory only).
	MemoryPath string `json:"memory_path"`
	// RepoMapMaxRunes bounds the repo-map section of the task prompt
	// (0 = disabled; negative is invalid).
	RepoMapMaxRunes int `json:"repo_map_max_runes"`
	// ShellEnabled registers the audited run_command tool (ADR-011).
	// Off by default: file tools only.
	ShellEnabled bool `json:"shell_enabled"`
	// ShellAllowlist lists extra bare program names (no paths) allowed
	// for run_command beyond the built-in go/gofmt/git policies.
	ShellAllowlist []string `json:"shell_allowlist"`
	// ShellTimeoutSeconds is the default run_command timeout
	// (0 = 60s; the tool hard-caps any invocation at 600s).
	ShellTimeoutSeconds int `json:"shell_timeout_seconds"`
	// ShellAuditPath is where run_command audit entries are appended
	// (JSONL). Required when ShellEnabled; relative paths resolve under
	// the workspace.
	ShellAuditPath string `json:"shell_audit_path"`
	// RoutingMode selects provider tier routing: "single" (default, one
	// provider for everything), "phased" (strong tier for planning and
	// error recovery, fast tier otherwise), or "local" (all requests to
	// the local profile with hosted fallback). See ADR-013.
	RoutingMode string `json:"routing_mode"`
	// FastModel and StrongModel name the phased-routing tier models
	// (empty falls back to Model).
	FastModel   string `json:"fast_model"`
	StrongModel string `json:"strong_model"`
	// LocalModel and LocalBaseURL define the local-model profile
	// (e.g. Ollama at http://localhost:11434/v1). Empty LocalBaseURL
	// falls back to BaseURL.
	LocalModel   string `json:"local_model"`
	LocalBaseURL string `json:"local_base_url"`
	// ReflexionEnabled turns on verifier-gated self-critique cycles
	// (ADR-014). Off by default: a failed verification ends the run
	// unverified unless reflexion is enabled.
	ReflexionEnabled bool `json:"reflexion_enabled"`
	// ReflexionMax bounds reflection cycles per run (valid range
	// 0–5; 0 = agent default of 1). Runtime cost is bounded by this:
	// each cycle costs one extra brain call plus its repair budget.
	ReflexionMax int `json:"reflexion_max"`
	// ReflexionRepairIterations is the extra iteration budget granted
	// per reflection cycle (0 = max_iterations; valid range 0–64).
	ReflexionRepairIterations int `json:"reflexion_repair_iterations"`
	// ParallelTools bounds concurrent dispatch of one response's tool
	// calls (ADR-015). 0 or 1 = sequential (valid range 0–16). Results
	// are always reported in call order; same-path calls serialize.
	ParallelTools int `json:"parallel_tools"`
}

// Defaults returns the built-in configuration.
func Defaults() Config {
	return Config{
		Provider:              "mock",
		BaseURL:               "https://api.openai.com/v1",
		Workspace:             ".",
		MaxIterations:         8,
		RequestTimeoutSeconds: 120,
		MemoryPath:            ".agent-data/memory.json",
		RepoMapMaxRunes:       4000,
		ShellTimeoutSeconds:   60,
		ShellAuditPath:        ".agent-data/audit.jsonl",
		RoutingMode:           "single",
		ReflexionMax:          1,
		ParallelTools:         4,
	}
}

// Load reads path if it exists (a missing file yields defaults), then applies
// AGENT_GO_* environment overrides.
func Load(path string) (Config, error) {
	cfg := Defaults()
	if path != "" {
		data, err := os.ReadFile(path)
		switch {
		case err == nil:
			if err := json.Unmarshal(data, &cfg); err != nil {
				return cfg, fmt.Errorf("config: parse %s: %w", path, err)
			}
		case os.IsNotExist(err):
			// fall through with defaults
		default:
			return cfg, fmt.Errorf("config: read %s: %w", path, err)
		}
	}
	if err := cfg.applyEnv(); err != nil {
		return cfg, err
	}
	return cfg, nil
}

func (c *Config) applyEnv() error {
	get := func(v string) (string, bool) {
		s, ok := os.LookupEnv(v)
		return strings.TrimSpace(s), ok && strings.TrimSpace(s) != ""
	}
	if v, ok := get("AGENT_GO_PROVIDER"); ok {
		c.Provider = v
	}
	if v, ok := get("AGENT_GO_MODEL"); ok {
		c.Model = v
	}
	if v, ok := get("AGENT_GO_BASE_URL"); ok {
		c.BaseURL = v
	}
	if v, ok := get("AGENT_GO_WORKSPACE"); ok {
		c.Workspace = v
	}
	if v, ok := get("AGENT_GO_MEMORY_PATH"); ok {
		c.MemoryPath = v
	}
	if v, ok := get("AGENT_GO_MAX_ITERATIONS"); ok {
		n, err := strconv.Atoi(v)
		if err != nil {
			return fmt.Errorf("config: AGENT_GO_MAX_ITERATIONS=%q: %w", v, err)
		}
		c.MaxIterations = n
	}
	if v, ok := get("AGENT_GO_REQUEST_TIMEOUT_SECONDS"); ok {
		n, err := strconv.Atoi(v)
		if err != nil {
			return fmt.Errorf("config: AGENT_GO_REQUEST_TIMEOUT_SECONDS=%q: %w", v, err)
		}
		c.RequestTimeoutSeconds = n
	}
	if v, ok := get("AGENT_GO_REPO_MAP_MAX_RUNES"); ok {
		n, err := strconv.Atoi(v)
		if err != nil {
			return fmt.Errorf("config: AGENT_GO_REPO_MAP_MAX_RUNES=%q: %w", v, err)
		}
		c.RepoMapMaxRunes = n
	}
	if v, ok := get("AGENT_GO_SHELL_ENABLED"); ok {
		b, err := strconv.ParseBool(v)
		if err != nil {
			return fmt.Errorf("config: AGENT_GO_SHELL_ENABLED=%q: %w", v, err)
		}
		c.ShellEnabled = b
	}
	if v, ok := get("AGENT_GO_SHELL_ALLOWLIST"); ok {
		c.ShellAllowlist = nil
		for _, name := range strings.Split(v, ",") {
			if n := strings.TrimSpace(name); n != "" {
				c.ShellAllowlist = append(c.ShellAllowlist, n)
			}
		}
	}
	if v, ok := get("AGENT_GO_SHELL_TIMEOUT_SECONDS"); ok {
		n, err := strconv.Atoi(v)
		if err != nil {
			return fmt.Errorf("config: AGENT_GO_SHELL_TIMEOUT_SECONDS=%q: %w", v, err)
		}
		c.ShellTimeoutSeconds = n
	}
	if v, ok := get("AGENT_GO_SHELL_AUDIT_PATH"); ok {
		c.ShellAuditPath = v
	}
	if v, ok := get("AGENT_GO_ROUTING_MODE"); ok {
		c.RoutingMode = v
	}
	if v, ok := get("AGENT_GO_FAST_MODEL"); ok {
		c.FastModel = v
	}
	if v, ok := get("AGENT_GO_STRONG_MODEL"); ok {
		c.StrongModel = v
	}
	if v, ok := get("AGENT_GO_LOCAL_MODEL"); ok {
		c.LocalModel = v
	}
	if v, ok := get("AGENT_GO_LOCAL_BASE_URL"); ok {
		c.LocalBaseURL = v
	}
	if v, ok := get("AGENT_GO_REFLEXION_ENABLED"); ok {
		b, err := strconv.ParseBool(v)
		if err != nil {
			return fmt.Errorf("config: AGENT_GO_REFLEXION_ENABLED=%q: %w", v, err)
		}
		c.ReflexionEnabled = b
	}
	if v, ok := get("AGENT_GO_REFLEXION_MAX"); ok {
		n, err := strconv.Atoi(v)
		if err != nil {
			return fmt.Errorf("config: AGENT_GO_REFLEXION_MAX=%q: %w", v, err)
		}
		c.ReflexionMax = n
	}
	if v, ok := get("AGENT_GO_REFLEXION_REPAIR_ITERATIONS"); ok {
		n, err := strconv.Atoi(v)
		if err != nil {
			return fmt.Errorf("config: AGENT_GO_REFLEXION_REPAIR_ITERATIONS=%q: %w", v, err)
		}
		c.ReflexionRepairIterations = n
	}
	if v, ok := get("AGENT_GO_PARALLEL_TOOLS"); ok {
		n, err := strconv.Atoi(v)
		if err != nil {
			return fmt.Errorf("config: AGENT_GO_PARALLEL_TOOLS=%q: %w", v, err)
		}
		c.ParallelTools = n
	}
	return nil
}

// Validate checks the config for values that would make a run unsafe or
// useless. It never succeeds silently on a bad workspace.
func (c Config) Validate() error {
	switch strings.ToLower(c.Provider) {
	case "mock", "openai", "openai-compatible":
	default:
		return fmt.Errorf("config: unknown provider %q (want mock or openai)", c.Provider)
	}
	if c.Workspace == "" {
		return fmt.Errorf("config: workspace is empty")
	}
	if c.MaxIterations < 1 {
		return fmt.Errorf("config: max_iterations must be >= 1, got %d", c.MaxIterations)
	}
	if c.RepoMapMaxRunes < 0 {
		return fmt.Errorf("config: repo_map_max_runes must be >= 0, got %d", c.RepoMapMaxRunes)
	}
	if c.ShellTimeoutSeconds < 0 || c.ShellTimeoutSeconds > 600 {
		return fmt.Errorf("config: shell_timeout_seconds must be in [0, 600], got %d", c.ShellTimeoutSeconds)
	}
	for _, name := range c.ShellAllowlist {
		if name == "" || strings.ContainsAny(name, "/\\ \t") {
			return fmt.Errorf("config: shell_allowlist entry %q must be a bare program name (no paths or whitespace)", name)
		}
	}
	if c.ShellEnabled && c.ShellAuditPath == "" {
		return fmt.Errorf("config: shell_enabled requires shell_audit_path (run_command audit logging is mandatory)")
	}
	switch c.NormalizedRouting() {
	case "single":
	case "phased":
		if c.NormalizedProvider() == "openai" {
			if c.Model == "" && c.StrongModel == "" {
				return fmt.Errorf("config: routing_mode=phased requires model or strong_model")
			}
			if c.Model == "" && c.FastModel == "" {
				return fmt.Errorf("config: routing_mode=phased requires model or fast_model")
			}
		}
	case "local":
		if c.NormalizedProvider() == "openai" && c.Model == "" && c.LocalModel == "" {
			return fmt.Errorf("config: routing_mode=local requires local_model or model")
		}
	default:
		return fmt.Errorf("config: unknown routing_mode %q (want single, phased, or local)", c.RoutingMode)
	}
	if c.ReflexionMax < 0 || c.ReflexionMax > 5 {
		return fmt.Errorf("config: reflexion_max must be in [0, 5], got %d", c.ReflexionMax)
	}
	if c.ReflexionRepairIterations < 0 || c.ReflexionRepairIterations > 64 {
		return fmt.Errorf("config: reflexion_repair_iterations must be in [0, 64], got %d", c.ReflexionRepairIterations)
	}
	if c.ParallelTools < 0 || c.ParallelTools > 16 {
		return fmt.Errorf("config: parallel_tools must be in [0, 16], got %d", c.ParallelTools)
	}
	if c.RequestTimeoutSeconds < 1 {
		c.RequestTimeoutSeconds = 120
	}
	return nil
}

// NormalizedProvider returns the canonical (lowercase) provider name.
func (c Config) NormalizedProvider() string {
	p := strings.ToLower(c.Provider)
	if p == "openai-compatible" {
		return "openai"
	}
	return p
}

// NormalizedRouting returns the canonical routing mode: "single" (the
// default when unset), "phased", or "local". Unknown values are returned
// lowercased so Validate can reject them by name.
func (c Config) NormalizedRouting() string {
	switch strings.ToLower(strings.TrimSpace(c.RoutingMode)) {
	case "", "single":
		return "single"
	case "phased":
		return "phased"
	case "local":
		return "local"
	default:
		return strings.ToLower(strings.TrimSpace(c.RoutingMode))
	}
}

// APIKey returns the provider API key from the environment only.
// AGENT_GO_API_KEY takes precedence over OPENAI_API_KEY.
func APIKey() string {
	if v := strings.TrimSpace(os.Getenv("AGENT_GO_API_KEY")); v != "" {
		return v
	}
	return strings.TrimSpace(os.Getenv("OPENAI_API_KEY"))
}

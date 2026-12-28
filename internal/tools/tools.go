// Package tools defines the Tool interface and Registry that the agent loop
// dispatches model-requested tool calls through.
//
// Design rules enforced here and in concrete tools:
//   - Every tool call goes through the registry: unknown tools are errors,
//     never silently ignored.
//   - Tools receive a ToolContext carrying the workspace jail; file tools
//     cannot touch anything outside it.
//   - File tools are jailed to the workspace. The shell tool
//     (run_command, Phase 3) is opt-in only, allowlisted, timeout-bounded,
//     and audit-logged; the CLI registers it only when shell_enabled is
//     set (ADR-011 supersedes ADR-006's blanket no-shell rule for v1).
//     Capabilities are added one reviewed tool at a time.
package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"

	"github.com/anish932-hash/agent-go/internal/brain"
	"github.com/anish932-hash/agent-go/internal/security"
)

// ToolContext is what a tool may rely on during execution.
type ToolContext struct {
	Context   context.Context
	Jail      *security.Jail
	Workspace string
	// Audit is the append-only audit logger for privileged tools
	// (run_command). Nil means auditing is unavailable; such tools must
	// fail closed rather than execute unaudited.
	Audit *security.AuditLogger
}

// Tool is a single capability the model can request.
type Tool interface {
	Spec() brain.ToolSpec
	Run(ctx ToolContext, args json.RawMessage) (string, error)
}

// Registry is an allowlist of tools keyed by name.
type Registry struct {
	tools map[string]Tool
}

// NewRegistry builds an empty registry.
func NewRegistry() *Registry { return &Registry{tools: map[string]Tool{}} }

// Register adds a tool. Duplicate names are an error: silent overwrite would
// make the effective capability set ambiguous.
func (r *Registry) Register(t Tool) error {
	name := t.Spec().Name
	if name == "" {
		return fmt.Errorf("tools: tool with empty name")
	}
	if _, exists := r.tools[name]; exists {
		return fmt.Errorf("tools: duplicate tool %q", name)
	}
	r.tools[name] = t
	return nil
}

// MustRegister registers tools and panics on error (for static wiring in main).
func (r *Registry) MustRegister(ts ...Tool) *Registry {
	for _, t := range ts {
		if err := r.Register(t); err != nil {
			panic(err)
		}
	}
	return r
}

// Specs returns tool specs for the model, sorted by name for determinism.
func (r *Registry) Specs() []brain.ToolSpec {
	names := make([]string, 0, len(r.tools))
	for n := range r.tools {
		names = append(names, n)
	}
	sort.Strings(names)
	specs := make([]brain.ToolSpec, 0, len(names))
	for _, n := range names {
		specs = append(specs, r.tools[n].Spec())
	}
	return specs
}

// Names returns registered tool names, sorted.
func (r *Registry) Names() []string {
	names := make([]string, 0, len(r.tools))
	for n := range r.tools {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// Dispatch runs one tool call. Unknown tools and malformed arguments are
// returned as errors so the agent loop can feed them back to the model as
// observations instead of crashing the run.
func (r *Registry) Dispatch(ctx ToolContext, call brain.ToolCall) (string, error) {
	t, ok := r.tools[call.Name]
	if !ok {
		return "", fmt.Errorf("tools: unknown tool %q", call.Name)
	}
	if len(call.Arguments) > 0 && !json.Valid(call.Arguments) {
		return "", fmt.Errorf("tools: tool %q arguments are not valid JSON", call.Name)
	}
	out, err := t.Run(ctx, call.Arguments)
	if err != nil {
		return "", err
	}
	return security.RedactSecrets(out), nil
}

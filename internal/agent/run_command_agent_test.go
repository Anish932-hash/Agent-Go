package agent

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/anish932-hash/agent-go/internal/brain"
	"github.com/anish932-hash/agent-go/internal/memory"
	"github.com/anish932-hash/agent-go/internal/security"
	"github.com/anish932-hash/agent-go/internal/tools"
	"github.com/anish932-hash/agent-go/internal/verify"
)

// End-to-end: the loop dispatches run_command through the registry with the
// agent's audit logger in ToolContext, and the invocation lands in the
// audit log. This is the wiring `agent-go run --shell` relies on.
func TestAgentRunCommandEndToEndAudited(t *testing.T) {
	dir := t.TempDir()
	jail, err := security.NewJail(dir)
	if err != nil {
		t.Fatal(err)
	}
	auditPath := filepath.Join(dir, ".agent-data", "audit.jsonl")
	reg := tools.DefaultRegistry().MustRegister(tools.RunCommandTool{
		Policy: tools.ShellPolicy{Enabled: true, ExtraAllowlist: []string{"echo"}},
	})

	args, _ := json.Marshal(map[string]any{"argv": []string{"echo", "hello-from-shell"}})
	mock := brain.NewMockProvider(
		brain.Response{ToolCalls: []brain.ToolCall{{ID: "c1", Name: "run_command", Arguments: args}}},
		brain.Response{Content: "echo ran"},
	)
	a := &Agent{
		Brain:         brain.NewGateway(mock),
		Tools:         reg,
		Jail:          jail,
		Memory:        memory.NewMemStore(),
		Verifier:      verify.NoopVerifier{},
		Audit:         security.NewAuditLogger(auditPath),
		MaxIterations: 3,
	}
	res, err := a.Run(context.Background(), "echo hello-from-shell")
	if err != nil {
		t.Fatal(err)
	}
	if res.FinalAnswer != "echo ran" || len(res.ToolCalls) != 1 || res.ToolCalls[0].Name != "run_command" {
		t.Fatalf("unexpected result: %+v", res)
	}
	if !strings.Contains(res.ToolCalls[0].Result, "hello-from-shell") {
		t.Fatalf("tool result missing echo output: %+v", res.ToolCalls[0])
	}

	data, err := os.ReadFile(auditPath)
	if err != nil {
		t.Fatalf("audit log missing: %v", err)
	}
	if !strings.Contains(string(data), `"allowed":true`) || !strings.Contains(string(data), "hello-from-shell") {
		t.Fatalf("audit log does not record the allowed invocation:\n%s", data)
	}
}

func TestAgentRunCommandWithoutAuditFailsClosed(t *testing.T) {
	dir := t.TempDir()
	jail, err := security.NewJail(dir)
	if err != nil {
		t.Fatal(err)
	}
	reg := tools.DefaultRegistry().MustRegister(tools.RunCommandTool{
		Policy: tools.ShellPolicy{Enabled: true, ExtraAllowlist: []string{"echo"}},
	})
	args, _ := json.Marshal(map[string]any{"argv": []string{"echo", "hi"}})
	mock := brain.NewMockProvider(
		brain.Response{ToolCalls: []brain.ToolCall{{ID: "c1", Name: "run_command", Arguments: args}}},
		brain.Response{Content: "recovered"},
	)
	a := &Agent{
		Brain:         brain.NewGateway(mock),
		Tools:         reg,
		Jail:          jail,
		Memory:        memory.NewMemStore(),
		Verifier:      verify.NoopVerifier{},
		MaxIterations: 3,
		// Audit deliberately nil: the tool must refuse, the loop must
		// surface the denial as an observation and still finish.
	}
	res, err := a.Run(context.Background(), "echo hi")
	if err != nil {
		t.Fatal(err)
	}
	if res.FinalAnswer != "recovered" {
		t.Fatalf("final answer = %q", res.FinalAnswer)
	}
	if len(res.ToolCalls) != 1 || !strings.Contains(res.ToolCalls[0].Error, "audit") {
		t.Fatalf("expected audited-denial tool error, got %+v", res.ToolCalls)
	}
}

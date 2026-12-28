package agent

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/anish932-hash/agent-go/internal/brain"
	"github.com/anish932-hash/agent-go/internal/memory"
	"github.com/anish932-hash/agent-go/internal/security"
	"github.com/anish932-hash/agent-go/internal/tools"
	"github.com/anish932-hash/agent-go/internal/verify"
)

func testAgent(t *testing.T, script ...brain.Response) (*Agent, string, *memory.MemStore) {
	t.Helper()
	dir := t.TempDir()
	jail, err := security.NewJail(dir)
	if err != nil {
		t.Fatal(err)
	}
	mem := memory.NewMemStore()
	a := &Agent{
		Brain:         brain.NewGateway(brain.NewMockProvider(script...)),
		Tools:         tools.DefaultRegistry(),
		Jail:          jail,
		Memory:        mem,
		Verifier:      verify.NoopVerifier{},
		MaxIterations: 4,
	}
	return a, dir, mem
}

func TestRunToolThenFinalWithVerificationAndMemory(t *testing.T) {
	args, _ := json.Marshal(map[string]string{"path": "hello.txt", "content": "from agent"})
	a, dir, mem := testAgent(t,
		brain.Response{ToolCalls: []brain.ToolCall{{ID: "c1", Name: "write_file", Arguments: args}}},
		brain.Response{Content: "created hello.txt"},
	)
	res, err := a.Run(context.Background(), "create hello.txt")
	if err != nil {
		t.Fatal(err)
	}
	if res.FinalAnswer != "created hello.txt" || res.Iterations != 2 || len(res.ToolCalls) != 1 {
		t.Fatalf("unexpected result: %+v", res)
	}
	data, err := os.ReadFile(filepath.Join(dir, "hello.txt"))
	if err != nil || string(data) != "from agent" {
		t.Fatalf("file = %q, err=%v", data, err)
	}
	if res.Verified {
		t.Error("NoopVerifier must never report verified=true")
	}
	eps, _ := mem.Recent(context.Background(), 0)
	if len(eps) != 1 || eps[0].Task != "create hello.txt" {
		t.Fatalf("memory episodes = %+v", eps)
	}
}

func TestToolErrorBecomesObservationNotCrash(t *testing.T) {
	args, _ := json.Marshal(map[string]string{"path": "../evil.txt", "content": "x"})
	a, _, _ := testAgent(t,
		brain.Response{ToolCalls: []brain.ToolCall{{ID: "c1", Name: "write_file", Arguments: args}}},
		brain.Response{Content: "recovered after error"},
	)
	res, err := a.Run(context.Background(), "try to escape")
	if err != nil {
		t.Fatal(err)
	}
	if res.FinalAnswer != "recovered after error" {
		t.Fatalf("final = %q", res.FinalAnswer)
	}
	if len(res.ToolCalls) != 1 || res.ToolCalls[0].Error == "" {
		t.Fatalf("expected recorded tool error: %+v", res.ToolCalls)
	}
}

func TestMaxIterationsBound(t *testing.T) {
	args, _ := json.Marshal(map[string]string{"path": "a.txt", "content": "loop"})
	a, _, _ := testAgent(t,
		brain.Response{ToolCalls: []brain.ToolCall{{ID: "c1", Name: "write_file", Arguments: args}}},
		brain.Response{ToolCalls: []brain.ToolCall{{ID: "c2", Name: "write_file", Arguments: args}}},
		brain.Response{ToolCalls: []brain.ToolCall{{ID: "c3", Name: "write_file", Arguments: args}}},
		brain.Response{ToolCalls: []brain.ToolCall{{ID: "c4", Name: "write_file", Arguments: args}}},
	)
	a.MaxIterations = 4
	_, err := a.Run(context.Background(), "loop forever")
	if !errors.Is(err, ErrMaxIterations) {
		t.Fatalf("err = %v, want ErrMaxIterations", err)
	}
}

func TestBrainFailurePropagatesWithPartialResult(t *testing.T) {
	a, _, _ := testAgent(t) // empty script -> mock exhausted immediately
	res, err := a.Run(context.Background(), "anything")
	if err == nil {
		t.Fatal("expected error")
	}
	if res.Iterations != 1 {
		t.Fatalf("iterations = %d, want 1", res.Iterations)
	}
}

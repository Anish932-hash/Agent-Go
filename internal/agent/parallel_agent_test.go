package agent

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/anish932-hash/agent-go/internal/brain"
	"github.com/anish932-hash/agent-go/internal/memory"
	"github.com/anish932-hash/agent-go/internal/security"
	"github.com/anish932-hash/agent-go/internal/tools"
	"github.com/anish932-hash/agent-go/internal/verify"
)

// probeTool sleeps and tracks peak concurrency, to prove overlap (or
// its absence) in batch dispatch.
type probeTool struct {
	delay time.Duration
	cur   atomic.Int32
	peak  atomic.Int32
}

func (p *probeTool) Spec() brain.ToolSpec {
	return brain.ToolSpec{
		Name:        "probe",
		Description: "test probe: sleeps, echoes id",
		Parameters:  json.RawMessage(`{"type":"object","properties":{"id":{"type":"string"}}}`),
	}
}

func (p *probeTool) Run(_ tools.ToolContext, args json.RawMessage) (string, error) {
	n := p.cur.Add(1)
	for {
		old := p.peak.Load()
		if n <= old || p.peak.CompareAndSwap(old, n) {
			break
		}
	}
	time.Sleep(p.delay)
	p.cur.Add(-1)
	var a struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(args, &a)
	return "probe:" + a.ID, nil
}

type panicTool struct{}

func (panicTool) Spec() brain.ToolSpec {
	return brain.ToolSpec{Name: "boom", Description: "always panics", Parameters: json.RawMessage(`{"type":"object"}`)}
}

func (panicTool) Run(_ tools.ToolContext, _ json.RawMessage) (string, error) {
	panic("kaboom")
}

func parallelAgent(t *testing.T, reg *tools.Registry, parallel int, script ...brain.Response) (*Agent, string) {
	t.Helper()
	dir := t.TempDir()
	jail, err := security.NewJail(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := &Agent{
		Brain:         brain.NewGateway(brain.NewMockProvider(script...)),
		Tools:         reg,
		Jail:          jail,
		Memory:        memory.NewMemStore(),
		Verifier:      verify.NoopVerifier{},
		MaxIterations: 4,
		ParallelTools: parallel,
	}
	return a, dir
}

func probeBatch(n int) brain.Response {
	r := brain.Response{}
	for i := 0; i < n; i++ {
		args := `{"id":"` + string(rune('0'+i)) + `"}`
		r.ToolCalls = append(r.ToolCalls, brain.ToolCall{
			ID: string(rune('a' + i)), Name: "probe", Arguments: json.RawMessage(args),
		})
	}
	return r
}

func TestParallelDispatchOverlapsAndPreservesOrder(t *testing.T) {
	probe := &probeTool{delay: 150 * time.Millisecond}
	reg := tools.NewRegistry().MustRegister(probe)
	a, _ := parallelAgent(t, reg, 4, probeBatch(4), brain.Response{Content: "done"})

	start := time.Now()
	res, err := a.Run(context.Background(), "probe four times")
	elapsed := time.Since(start)
	if err != nil {
		t.Fatal(err)
	}
	if res.FinalAnswer != "done" || len(res.ToolCalls) != 4 {
		t.Fatalf("result %+v", res)
	}
	if got := probe.peak.Load(); got < 3 {
		t.Fatalf("peak concurrency = %d, want >= 3 (serial would be 1)", got)
	}
	if elapsed >= 450*time.Millisecond {
		t.Fatalf("elapsed %v >= 450ms; 4x150ms calls did not overlap", elapsed)
	}
	for i, rec := range res.ToolCalls {
		want := "probe:" + string(rune('0'+i))
		if rec.Result != want {
			t.Fatalf("tool call %d result = %q, want %q (call order must be preserved)", i, rec.Result, want)
		}
	}
}

func TestSequentialDispatchWhenParallelToolsIsOne(t *testing.T) {
	probe := &probeTool{delay: 120 * time.Millisecond}
	reg := tools.NewRegistry().MustRegister(probe)
	a, _ := parallelAgent(t, reg, 1, probeBatch(3), brain.Response{Content: "done"})

	start := time.Now()
	res, err := a.Run(context.Background(), "probe three times")
	elapsed := time.Since(start)
	if err != nil {
		t.Fatal(err)
	}
	if got := probe.peak.Load(); got != 1 {
		t.Fatalf("peak concurrency = %d, want 1 in sequential mode", got)
	}
	if elapsed < 300*time.Millisecond {
		t.Fatalf("elapsed %v < 300ms; sequential calls overlapped", elapsed)
	}
	if len(res.ToolCalls) != 3 {
		t.Fatalf("tool calls = %d, want 3", len(res.ToolCalls))
	}
}

func TestParallelSamePathSerializesInCallOrder(t *testing.T) {
	mk := func(id, name string, args map[string]string) brain.ToolCall {
		b, _ := json.Marshal(args)
		return brain.ToolCall{ID: id, Name: name, Arguments: b}
	}
	batch := brain.Response{ToolCalls: []brain.ToolCall{
		mk("1", "write_file", map[string]string{"path": "a.txt", "content": "first"}),
		mk("2", "write_file", map[string]string{"path": "a.txt", "content": "second"}),
		mk("3", "read_file", map[string]string{"path": "a.txt"}),
	}}
	a, dir := parallelAgent(t, tools.DefaultRegistry(), 4, batch, brain.Response{Content: "done"})

	res, err := a.Run(context.Background(), "write twice, read once")
	if err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(dir, "a.txt")); err != nil || string(data) != "second" {
		t.Fatalf("a.txt = %q err=%v, want 'second' (last write in call order wins)", data, err)
	}
	if len(res.ToolCalls) != 3 || !strings.Contains(res.ToolCalls[2].Result, "second") {
		t.Fatalf("read result = %+v, want it to observe 'second'", res.ToolCalls)
	}
}

func TestParallelPanickingToolBecomesObservation(t *testing.T) {
	reg := tools.NewRegistry().MustRegister(panicTool{})
	batch := brain.Response{ToolCalls: []brain.ToolCall{
		{ID: "1", Name: "boom", Arguments: json.RawMessage(`{}`)},
	}}
	a, _ := parallelAgent(t, reg, 4, batch, brain.Response{Content: "recovered"})

	res, err := a.Run(context.Background(), "call the panicking tool")
	if err != nil {
		t.Fatal(err)
	}
	if res.FinalAnswer != "recovered" {
		t.Fatalf("final = %q, want recovered (panic must not crash the run)", res.FinalAnswer)
	}
	if len(res.ToolCalls) != 1 || !strings.Contains(res.ToolCalls[0].Error, "panicked") {
		t.Fatalf("tool record = %+v, want panicked error", res.ToolCalls)
	}
}

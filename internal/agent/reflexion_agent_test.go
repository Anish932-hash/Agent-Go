package agent

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/anish932-hash/agent-go/internal/brain"
	"github.com/anish932-hash/agent-go/internal/memory"
	"github.com/anish932-hash/agent-go/internal/security"
	"github.com/anish932-hash/agent-go/internal/tools"
	"github.com/anish932-hash/agent-go/internal/verify"
)

// failThenPassVerifier fails its first Verify call (a check really ran),
// then passes. It models "model declared done, build was broken".
type failThenPassVerifier struct{ calls atomic.Int32 }

func (v *failThenPassVerifier) Verify(_ context.Context, _ string) (verify.Result, error) {
	if v.calls.Add(1) == 1 {
		return verify.Result{OK: false, Checked: []string{"stub-check"}, Output: "build failed: undefined: x"}, nil
	}
	return verify.Result{OK: true, Checked: []string{"stub-check"}, Output: "ok"}, nil
}

type alwaysFailVerifier struct{}

func (alwaysFailVerifier) Verify(_ context.Context, _ string) (verify.Result, error) {
	return verify.Result{OK: false, Checked: []string{"stub-check"}, Output: "still broken"}, nil
}

func reflexAgent(t *testing.T, v verify.Verifier, script ...brain.Response) (*Agent, string, *brain.MockProvider, *memory.MemStore) {
	t.Helper()
	dir := t.TempDir()
	jail, err := security.NewJail(dir)
	if err != nil {
		t.Fatal(err)
	}
	mock := brain.NewMockProvider(script...)
	mem := memory.NewMemStore()
	a := &Agent{
		Brain:         brain.NewGateway(mock),
		Tools:         tools.DefaultRegistry(),
		Jail:          jail,
		Memory:        mem,
		Verifier:      v,
		MaxIterations: 6,
		Reflexion:     true,
	}
	return a, dir, mock, mem
}

func TestReflexionRepairsAfterVerifyFailure(t *testing.T) {
	a, dir, _, mem := reflexAgent(t, &failThenPassVerifier{},
		brain.Response{Content: "done v1"},
		brain.Response{Content: "root cause: call to undefined x; remove it"},
		toolResp("", "write_file", map[string]string{"path": "ok.txt", "content": "ok"}, 5, 5),
		brain.Response{Content: "done v2"},
	)
	var events []Event
	a.OnEvent = func(ev Event) { events = append(events, ev) }

	res, err := a.Run(context.Background(), "create ok.txt")
	if err != nil {
		t.Fatal(err)
	}
	if !res.Verified {
		t.Fatalf("expected verified after repair, got %+v", res)
	}
	if res.Reflections != 1 || len(res.ReflectionTexts) != 1 || !strings.Contains(res.ReflectionTexts[0], "root cause") {
		t.Fatalf("reflections = %d texts=%v, want 1 containing root cause", res.Reflections, res.ReflectionTexts)
	}
	if res.FinalAnswer != "done v2" || res.Iterations != 3 {
		t.Fatalf("final=%q iterations=%d, want 'done v2'/3", res.FinalAnswer, res.Iterations)
	}
	if data, err := os.ReadFile(filepath.Join(dir, "ok.txt")); err != nil || string(data) != "ok" {
		t.Fatalf("ok.txt = %q err=%v", data, err)
	}
	sawReflection := false
	for _, ev := range events {
		if ev.Type == "reflection" {
			sawReflection = true
		}
	}
	if !sawReflection {
		t.Fatalf("expected a reflection event in %v", events)
	}
	eps, err := mem.Recent(context.Background(), 10)
	if err != nil {
		t.Fatal(err)
	}
	foundReflection := false
	for _, ep := range eps {
		if strings.HasSuffix(ep.Task, "[reflection]") {
			foundReflection = true
		}
	}
	if !foundReflection {
		t.Fatalf("reflection not remembered in memory: %+v", eps)
	}
}

func TestReflexionDisabledNeverCallsBrainAgain(t *testing.T) {
	a, _, mock, _ := reflexAgent(t, &failThenPassVerifier{}, brain.Response{Content: "done v1"})
	a.Reflexion = false

	res, err := a.Run(context.Background(), "task")
	if err != nil {
		t.Fatal(err)
	}
	if res.Verified || res.Reflections != 0 || res.FinalAnswer != "done v1" {
		t.Fatalf("unexpected result %+v", res)
	}
	if len(mock.Requests) != 1 {
		t.Fatalf("brain calls = %d, want 1 (no reflection call when disabled)", len(mock.Requests))
	}
}

func TestReflexionBrainErrorFinishesUnverified(t *testing.T) {
	// Script has no reflection response: the critique call exhausts the
	// mock. The run must still finish (unverified), not fail.
	a, _, _, _ := reflexAgent(t, &failThenPassVerifier{}, brain.Response{Content: "done v1"})

	res, err := a.Run(context.Background(), "task")
	if err != nil {
		t.Fatalf("reflection failure must not fail the run: %v", err)
	}
	if res.Verified || res.Reflections != 0 || res.FinalAnswer != "done v1" {
		t.Fatalf("unexpected result %+v", res)
	}
}

func TestReflexionMaxCyclesExhausted(t *testing.T) {
	a, _, mock, _ := reflexAgent(t, alwaysFailVerifier{},
		brain.Response{Content: "v1"},
		brain.Response{Content: "reflection one"},
		brain.Response{Content: "v2"},
		brain.Response{Content: "should never be consumed"},
	)
	a.ReflexionMax = 1

	res, err := a.Run(context.Background(), "task")
	if err != nil {
		t.Fatal(err)
	}
	if res.Reflections != 1 || res.Verified || res.FinalAnswer != "v2" || res.Iterations != 2 {
		t.Fatalf("result %+v, want 1 reflection, unverified, v2, 2 iterations", res)
	}
	if len(mock.Requests) != 3 {
		t.Fatalf("brain calls = %d, want 3 (final, reflection, final)", len(mock.Requests))
	}
}

func TestReflexionTierAttributionPhased(t *testing.T) {
	a, _, _, _ := reflexAgent(t, &failThenPassVerifier{},
		brain.Response{Content: "v1", InputTokens: 10, OutputTokens: 5},
		brain.Response{Content: "root cause", InputTokens: 20, OutputTokens: 6},
		toolResp("", "write_file", map[string]string{"path": "ok.txt", "content": "ok"}, 30, 7),
		brain.Response{Content: "v2", InputTokens: 40, OutputTokens: 8},
	)
	a.Routing = "phased"

	res, err := a.Run(context.Background(), "task")
	if err != nil {
		t.Fatal(err)
	}
	strong := res.TierStats[brain.TierStrong]
	if strong.Calls != 3 || strong.InputTokens != 60 || strong.OutputTokens != 18 {
		t.Fatalf("strong = %+v, want 3 calls 60/18 (iter1 + reflection + repair)", strong)
	}
	fast := res.TierStats[brain.TierFast]
	if fast.Calls != 1 || fast.InputTokens != 40 || fast.OutputTokens != 8 {
		t.Fatalf("fast = %+v, want 1 call 40/8 (final iteration)", fast)
	}
}

func TestReflexionNeedsRealVerifierSignal(t *testing.T) {
	// No verifier at all: nothing to reflect on.
	a, _, mock, _ := reflexAgent(t, nil, brain.Response{Content: "done"})
	res, err := a.Run(context.Background(), "task")
	if err != nil {
		t.Fatal(err)
	}
	if res.Reflections != 0 || len(mock.Requests) != 1 {
		t.Fatalf("nil verifier: reflections=%d calls=%d, want 0/1", res.Reflections, len(mock.Requests))
	}
	if !strings.Contains(res.VerifyOutput, "no verifier configured") {
		t.Fatalf("verify output = %q", res.VerifyOutput)
	}

	// Verifier present but every check skips (non-Go temp workspace):
	// unverified, but no reflection — there is no failure to critique.
	b, _, mock2, _ := reflexAgent(t, verify.DefaultChain(), brain.Response{Content: "done"})
	res2, err := b.Run(context.Background(), "task")
	if err != nil {
		t.Fatal(err)
	}
	if res2.Reflections != 0 || len(mock2.Requests) != 1 || res2.Verified {
		t.Fatalf("all-skipped: %+v calls=%d, want unverified, 0 reflections, 1 call", res2, len(mock2.Requests))
	}
}

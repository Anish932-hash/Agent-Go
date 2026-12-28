package agent

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/anish932-hash/agent-go/internal/brain"
	"github.com/anish932-hash/agent-go/internal/memory"
	"github.com/anish932-hash/agent-go/internal/security"
	"github.com/anish932-hash/agent-go/internal/tools"
	"github.com/anish932-hash/agent-go/internal/verify"
)

func routingAgent(t *testing.T, routing string, script ...brain.Response) *Agent {
	t.Helper()
	jail, err := security.NewJail(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return &Agent{
		Brain:         brain.NewGateway(brain.NewMockProvider(script...)),
		Tools:         tools.DefaultRegistry(),
		Jail:          jail,
		Memory:        memory.NewMemStore(),
		Verifier:      verify.NoopVerifier{},
		MaxIterations: 5,
		Routing:       routing,
	}
}

func toolResp(path, tool string, args map[string]string, inTok, outTok int) brain.Response {
	data, _ := json.Marshal(args)
	return brain.Response{
		ToolCalls:    []brain.ToolCall{{ID: "c1", Name: tool, Arguments: data}},
		InputTokens:  inTok,
		OutputTokens: outTok,
	}
}

// Phased policy: iteration 1 = strong, iteration after a tool error =
// strong (recovery), routine continuation = fast. Token usage is
// attributed to the tier requested for that iteration.
func TestTierForPhasedPolicy(t *testing.T) {
	a := routingAgent(t, "phased",
		toolResp("../evil.txt", "write_file", map[string]string{"path": "../evil.txt", "content": "x"}, 10, 5),
		toolResp("ok.txt", "write_file", map[string]string{"path": "ok.txt", "content": "ok"}, 20, 7),
		brain.Response{Content: "done", InputTokens: 30, OutputTokens: 9},
	)
	res, err := a.Run(context.Background(), "write ok.txt (after a failed escape attempt)")
	if err != nil {
		t.Fatal(err)
	}
	if res.FinalAnswer != "done" || len(res.ToolCalls) != 2 {
		t.Fatalf("unexpected result: %+v", res)
	}
	strong := res.TierStats[brain.TierStrong]
	if strong.Calls != 2 || strong.InputTokens != 30 || strong.OutputTokens != 12 {
		t.Fatalf("strong tier stats = %+v, want 2 calls 30/12 tok (iter1 + recovery iter2)", strong)
	}
	fast := res.TierStats[brain.TierFast]
	if fast.Calls != 1 || fast.InputTokens != 30 || fast.OutputTokens != 9 {
		t.Fatalf("fast tier stats = %+v, want 1 call 30/9 tok (final iteration)", fast)
	}
}

func TestTierForLocalMode(t *testing.T) {
	a := routingAgent(t, "local", brain.Response{Content: "done", InputTokens: 4, OutputTokens: 2})
	res, err := a.Run(context.Background(), "hi")
	if err != nil {
		t.Fatal(err)
	}
	st := res.TierStats[brain.TierLocal]
	if st.Calls != 1 || st.InputTokens != 4 || st.OutputTokens != 2 {
		t.Fatalf("local tier stats = %+v, want 1 call 4/2", st)
	}
}

func TestTierForSingleModeRecordsNothing(t *testing.T) {
	for _, routing := range []string{"", "single", "bogus"} {
		a := routingAgent(t, routing, brain.Response{Content: "done"})
		res, err := a.Run(context.Background(), "hi")
		if err != nil {
			t.Fatal(err)
		}
		if len(res.TierStats) != 0 {
			t.Fatalf("routing %q produced tier stats %+v, want none", routing, res.TierStats)
		}
	}
}

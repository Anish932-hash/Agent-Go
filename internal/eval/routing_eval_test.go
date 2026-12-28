package eval

import (
	"context"
	"testing"

	"github.com/anish932-hash/agent-go/internal/brain"
)

// Phase 5 A/B surface: with phased routing the create-text-file oracle
// (2 iterations: write, then final) must attribute iteration 1 to strong
// and iteration 2 (routine continuation) to fast.
func TestRunAllPhasedRoutingTierStats(t *testing.T) {
	tasks, err := LoadEmbedded()
	if err != nil {
		t.Fatal(err)
	}
	var task Task
	for _, tk := range tasks {
		if tk.ID == "create-text-file" {
			task = tk
		}
	}
	if task.ID == "" {
		t.Fatal("create-text-file task missing from embedded set")
	}

	opts := mockOpts(false)
	opts.RoutingMode = "phased"
	rep := RunAll(context.Background(), []Task{task}, opts)
	r := rep.Results[0]
	if !r.Passed {
		t.Fatalf("phased mock task failed: %+v", r)
	}
	if got := r.TierStats[brain.TierStrong].Calls; got != 1 {
		t.Fatalf("strong calls = %d, want 1 (iteration 1): %+v", got, r.TierStats)
	}
	if got := r.TierStats[brain.TierFast].Calls; got != 1 {
		t.Fatalf("fast calls = %d, want 1 (final iteration): %+v", got, r.TierStats)
	}
}

func TestRunAllSingleRoutingHasNoTierStats(t *testing.T) {
	tasks, err := LoadEmbedded()
	if err != nil {
		t.Fatal(err)
	}
	var task Task
	for _, tk := range tasks {
		if tk.ID == "create-text-file" {
			task = tk
		}
	}
	rep := RunAll(context.Background(), []Task{task}, mockOpts(false))
	r := rep.Results[0]
	if !r.Passed {
		t.Fatalf("single mock task failed: %+v", r)
	}
	if len(r.TierStats) != 0 {
		t.Fatalf("single mode tier stats = %+v, want empty", r.TierStats)
	}
}

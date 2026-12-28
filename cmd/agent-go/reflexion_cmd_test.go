package main

import "testing"

func TestCmdEvalReflexionAndParallelFlags(t *testing.T) {
	resetEvalEnv(t)
	for _, k := range []string{
		"AGENT_GO_REFLEXION_ENABLED", "AGENT_GO_REFLEXION_MAX",
		"AGENT_GO_REFLEXION_REPAIR_ITERATIONS", "AGENT_GO_PARALLEL_TOOLS",
	} {
		t.Setenv(k, "")
	}
	if code := run([]string{"eval", "--provider", "mock", "--reflexion", "--parallel-tools", "2", "--filter", "create-text-file"}); code != 0 {
		t.Fatalf("eval with --reflexion --parallel-tools 2 exit = %d, want 0", code)
	}
	// Out-of-range parallel-tools is a config validation error (exit 1),
	// never a silent clamp.
	if code := run([]string{"eval", "--provider", "mock", "--parallel-tools", "99", "--filter", "create-text-file"}); code != 1 {
		t.Fatalf("eval with --parallel-tools 99 exit = %d, want 1", code)
	}
}

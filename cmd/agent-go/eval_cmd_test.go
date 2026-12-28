package main

import "testing"

// resetEvalEnv pins the AGENT_GO_* inputs cmdEval reads so developer-shell
// state cannot leak into these tests (empty means unset for config env).
func resetEvalEnv(t *testing.T) {
	t.Helper()
	for _, k := range []string{
		"AGENT_GO_PROVIDER", "AGENT_GO_MODEL", "AGENT_GO_SHELL_ENABLED",
		"AGENT_GO_SHELL_ALLOWLIST", "AGENT_GO_SHELL_TIMEOUT_SECONDS",
		"AGENT_GO_SHELL_AUDIT_PATH", "AGENT_GO_REPO_MAP_MAX_RUNES",
		"AGENT_GO_MEMORY_PATH", "AGENT_GO_WORKSPACE", "AGENT_GO_BASE_URL",
	} {
		t.Setenv(k, "")
	}
}

func TestCmdEvalMockFilterPasses(t *testing.T) {
	resetEvalEnv(t)
	if code := run([]string{"eval", "--provider", "mock", "--filter", "create-text-file"}); code != 0 {
		t.Fatalf("eval create-text-file exit = %d, want 0", code)
	}
}

func TestCmdEvalNoMatchFails(t *testing.T) {
	resetEvalEnv(t)
	if code := run([]string{"eval", "--provider", "mock", "--filter", "does-not-exist"}); code != 1 {
		t.Fatalf("eval no-match exit = %d, want 1", code)
	}
}

func TestCmdEvalShellTaskGating(t *testing.T) {
	resetEvalEnv(t)
	// Without --shell the only matched task is skipped and nothing passes:
	// exit must be 1 so CI cannot mistake "skipped" for success.
	if code := run([]string{"eval", "--provider", "mock", "--filter", "vet-fix"}); code != 1 {
		t.Fatalf("eval shell-task without --shell exit = %d, want 1", code)
	}
	// With --shell the same task runs and passes.
	if code := run([]string{"eval", "--provider", "mock", "--filter", "vet-fix", "--shell"}); code != 0 {
		t.Fatalf("eval shell-task with --shell exit = %d, want 0", code)
	}
}

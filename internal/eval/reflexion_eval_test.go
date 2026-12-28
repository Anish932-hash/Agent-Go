package eval

import (
	"context"
	"testing"
)

// A task whose workspace does not build until the scripted oracle
// repairs it *after* a reflection cycle: step 1 declares done with the
// code still broken (verification must fail), step 2 is the critique,
// step 3 is the repair write, step 4 declares done again.
const reflexionTaskJSON = `[{
	"id": "reflexion-repair",
	"title": "Repair after failed verification",
	"prompt": "Fix main.go so it builds",
	"setup": {
		"go.mod": "module example.com/eval\n\ngo 1.27\n",
		"main.go": "package main\n\nfunc main() { undefinedThing() }\n"
	},
	"script": [
		{"content": "All fixed."},
		{"content": "root cause: undefinedThing does not exist; remove the call"},
		{"tool_calls": [{"name": "write_file", "arguments": {"path": "main.go", "content": "package main\n\nfunc main() {}\n"}}]},
		{"content": "Repaired: removed the undefined call."}
	],
	"expect": [
		{"type": "file_contains", "path": "main.go", "contains": "func main() {}"},
		{"type": "command", "argv": ["go", "build", "./..."]}
	]
}]`

func reflexionTask(t *testing.T) Task {
	t.Helper()
	tasks, err := ParseTasks([]byte(reflexionTaskJSON))
	if err != nil {
		t.Fatal(err)
	}
	return tasks[0]
}

// Reflexion A/B surface (ADR-014): with reflexion enabled the task
// passes via a verification-failure → critique → repair cycle; with it
// disabled the same script ends unverified and the expectations fail.
func TestRunAllReflexionRepairsAndPasses(t *testing.T) {
	opts := mockOpts(false)
	opts.Reflexion = true
	rep := RunAll(context.Background(), []Task{reflexionTask(t)}, opts)
	r := rep.Results[0]
	if !r.Passed {
		t.Fatalf("reflexion task failed: %+v", r)
	}
	if !r.Verified {
		t.Fatalf("expected verified after repair: %+v", r)
	}
	if r.Reflections != 1 {
		t.Fatalf("reflections = %d, want 1", r.Reflections)
	}
}

func TestRunAllReflexionDisabledFailsHonestly(t *testing.T) {
	opts := mockOpts(false) // Reflexion off
	rep := RunAll(context.Background(), []Task{reflexionTask(t)}, opts)
	r := rep.Results[0]
	if r.Passed {
		t.Fatalf("task passed without reflexion; broken code should fail expectations: %+v", r)
	}
	if r.Reflections != 0 {
		t.Fatalf("reflections = %d, want 0 when disabled", r.Reflections)
	}
	if r.Verified {
		t.Fatalf("broken code reported verified: %+v", r)
	}
}

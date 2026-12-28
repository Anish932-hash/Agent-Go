package eval

import (
	"context"
	"strings"
	"testing"
)

func TestLoadEmbeddedTasks(t *testing.T) {
	tasks, err := LoadEmbedded()
	if err != nil {
		t.Fatal(err)
	}
	if len(tasks) < 5 {
		t.Fatalf("embedded set has %d tasks, want >= 5", len(tasks))
	}
	seen := map[string]bool{}
	shellTasks := 0
	for _, task := range tasks {
		if seen[task.ID] {
			t.Fatalf("duplicate embedded task id %q", task.ID)
		}
		seen[task.ID] = true
		if task.Prompt == "" || len(task.Expect) == 0 {
			t.Fatalf("task %q incomplete: %+v", task.ID, task)
		}
		if len(task.Script) == 0 {
			t.Fatalf("task %q has no oracle script (mock mode would be unusable)", task.ID)
		}
		if task.RequiresShell {
			shellTasks++
		}
	}
	if shellTasks == 0 {
		t.Error("embedded set should include at least one shell-requiring task")
	}
}

func TestParseTasksValidation(t *testing.T) {
	cases := []struct {
		name string
		json string
	}{
		{"not json", `{nope`},
		{"duplicate ids", `[{"id":"a","prompt":"p","expect":[{"type":"file_exists","path":"x"}]},{"id":"a","prompt":"p","expect":[{"type":"file_exists","path":"x"}]}]`},
		{"missing prompt", `[{"id":"a","expect":[{"type":"file_exists","path":"x"}]}]`},
		{"no expectations", `[{"id":"a","prompt":"p"}]`},
		{"unknown expectation type", `[{"id":"a","prompt":"p","expect":[{"type":"teleport"}]}]`},
		{"command without argv", `[{"id":"a","prompt":"p","expect":[{"type":"command"}]}]`},
		{"contains without text", `[{"id":"a","prompt":"p","expect":[{"type":"file_contains","path":"x"}]}]`},
		{"script call without name", `[{"id":"a","prompt":"p","expect":[{"type":"file_exists","path":"x"}],"script":[{"tool_calls":[{"arguments":{}}]}]}]`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if _, err := ParseTasks([]byte(c.json)); err == nil {
				t.Fatalf("ParseTasks succeeded for %s, want error", c.name)
			}
		})
	}
}

func mockOpts(shell bool) Options {
	return Options{
		ProviderFactory: MockFactory(),
		ProviderName:    "mock (scripted-oracle)",
		Model:           "mock",
		ShellEnabled:    shell,
		MaxIterations:   8,
		RepoMapMaxRunes: 2000,
	}
}

func TestRunAllMockEmbeddedPasses(t *testing.T) {
	tasks, err := LoadEmbedded()
	if err != nil {
		t.Fatal(err)
	}
	rep := RunAll(context.Background(), tasks, mockOpts(true))
	if rep.Summary.Failed != 0 || rep.Summary.Skipped != 0 {
		t.Fatalf("summary = %+v, want all passed; results: %+v", rep.Summary, rep.Results)
	}
	if rep.Summary.Passed != len(tasks) {
		t.Fatalf("passed %d of %d", rep.Summary.Passed, len(tasks))
	}
	for _, r := range rep.Results {
		if !r.Passed {
			t.Errorf("task %s failed: run_err=%q setup_err=%q expectations=%+v", r.TaskID, r.RunError, r.SetupError, r.Expectations)
		}
		if !r.Verified {
			t.Errorf("task %s not verified (oracle leaves a clean, building, vet-clean module)", r.TaskID)
		}
	}
}

func TestRunAllShellTaskSkippedWithoutShell(t *testing.T) {
	tasks, err := LoadEmbedded()
	if err != nil {
		t.Fatal(err)
	}
	rep := RunAll(context.Background(), tasks, mockOpts(false))
	if rep.Summary.Skipped != 1 || rep.Summary.Failed != 0 {
		t.Fatalf("summary = %+v, want 1 skipped 0 failed", rep.Summary)
	}
	for _, r := range rep.Results {
		if r.TaskID == "vet-fix-with-shell" && !r.Skipped {
			t.Errorf("shell task should be skipped without shell: %+v", r)
		}
	}
}

func TestRunAllDetectsWrongOracle(t *testing.T) {
	// A deliberately wrong "oracle" (writes the wrong text) must be scored
	// as failing by the expectations — the harness measures outcomes, not
	// the model's confidence.
	task := Task{
		ID:     "wrong-oracle",
		Prompt: "Create a.txt containing hello",
		Setup:  map[string]string{"go.mod": "module example.com/eval\n\ngo 1.27\n", "doc.go": "package eval\n"},
		Script: []ScriptStep{
			{ToolCalls: []ScriptToolCall{{Name: "write_file", Arguments: []byte(`{"path":"a.txt","content":"goodbye\n"}`)}}},
			{Content: "done (wrongly)"},
		},
		Expect: []Expectation{{Type: ExpectFileContains, Path: "a.txt", Contains: "hello"}},
	}
	rep := RunAll(context.Background(), []Task{task}, mockOpts(false))
	if rep.Summary.Passed != 0 || rep.Summary.Failed != 1 {
		t.Fatalf("summary = %+v, want the wrong oracle to fail", rep.Summary)
	}
	r := rep.Results[0]
	if r.Passed {
		t.Fatal("task with wrong file content passed")
	}
	if len(r.Expectations) != 1 || r.Expectations[0].Passed || !strings.Contains(r.Expectations[0].Detail, "contains") {
		t.Fatalf("expectation result = %+v", r.Expectations)
	}
}

func TestRunAllUnknownExpectationTypeFails(t *testing.T) {
	// Constructed in code, bypassing ParseTasks validation: the runner must
	// still fail the task honestly rather than skip the unknown check.
	task := Task{
		ID:     "unknown-expectation",
		Prompt: "do nothing",
		Script: []ScriptStep{{Content: "done"}},
		Expect: []Expectation{{Type: "teleport"}},
	}
	rep := RunAll(context.Background(), []Task{task}, mockOpts(false))
	r := rep.Results[0]
	if r.Passed {
		t.Fatal("task with unknown expectation type passed")
	}
	if len(r.Expectations) != 1 || !strings.Contains(r.Expectations[0].Detail, "unknown expectation type") {
		t.Fatalf("expectation result = %+v", r.Expectations)
	}
}

func TestMockFactoryRequiresScript(t *testing.T) {
	if _, err := MockFactory()(Task{ID: "no-script"}); err == nil {
		t.Error("MockFactory accepted a task without a script")
	}
}

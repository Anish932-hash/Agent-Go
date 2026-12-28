// Package eval is Agent-Go's held-out task evaluation harness (Phase 4).
//
// A Task is a self-contained episode: setup files written into a fresh
// temporary workspace, a prompt for the agent, and expectations —
// machine-checkable outcomes (file contents, commands) scored host-side
// after the run. Expectations, not the model's prose, decide pass/fail.
//
// Two modes share the same task definitions:
//
//   - Scripted-oracle (mock brain): each task carries a `script` — the
//     exact response sequence a perfect model would emit. Running it
//     measures the harness wiring (loop, tools, verifier, expectations)
//     deterministically in CI. It says nothing about model quality and
//     is always labelled as such.
//   - Live (real provider): the same tasks are driven by a real model,
//     and the score (pass/fail per expectation, iterations, tool calls,
//     tokens, duration) is the measurement Phase 5 tuning will cite.
//
// Task sets are data (JSON), not code: `--tasks` can point at a private
// held-out set that never enters the repo, which is the point of calling
// them held-out. The embedded default set exists to exercise the harness.
package eval

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"strings"
)

//go:embed tasks.json
var embeddedTasksJSON []byte

// LoadEmbedded parses the built-in default task set.
func LoadEmbedded() ([]Task, error) { return ParseTasks(embeddedTasksJSON) }

// Expectation types understood by evaluateExpectations.
const (
	ExpectFileExists      = "file_exists"
	ExpectFileContains    = "file_contains"
	ExpectFileNotContains = "file_not_contains"
	ExpectCommand         = "command"
)

// Task is one held-out evaluation episode.
type Task struct {
	ID    string `json:"id"`
	Title string `json:"title,omitempty"`
	// Prompt is the task text given to the agent.
	Prompt string `json:"prompt"`
	// RequiresShell marks tasks whose oracle uses run_command; they are
	// skipped (not failed) unless the runner has shell enabled.
	RequiresShell bool `json:"requires_shell,omitempty"`
	// Setup maps workspace-relative paths to file contents written into a
	// fresh temp workspace before the run.
	Setup map[string]string `json:"setup,omitempty"`
	// Script is the scripted-oracle response sequence for mock mode.
	// Ignored in live mode.
	Script []ScriptStep `json:"script,omitempty"`
	// Expect lists the machine-checkable outcomes that decide pass/fail.
	Expect []Expectation `json:"expect"`
}

// ScriptStep is one scripted brain response for mock mode.
type ScriptStep struct {
	Content   string           `json:"content,omitempty"`
	ToolCalls []ScriptToolCall `json:"tool_calls,omitempty"`
}

// ScriptToolCall is one tool call inside a ScriptStep. Arguments is the raw
// JSON arguments object for the tool.
type ScriptToolCall struct {
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments,omitempty"`
}

// Expectation is one machine-checkable outcome. Which fields are used
// depends on Type (see the Expect* constants).
type Expectation struct {
	Type     string   `json:"type"`
	Path     string   `json:"path,omitempty"`
	Contains string   `json:"contains,omitempty"`
	Argv     []string `json:"argv,omitempty"`
}

// ParseTasks decodes and validates a task set. Validation is strict about
// shape (ids unique, prompts/expectations present, expectation fields
// consistent with their type) so a malformed held-out set fails loudly at
// load time instead of producing misleading scores.
func ParseTasks(data []byte) ([]Task, error) {
	var tasks []Task
	if err := json.Unmarshal(data, &tasks); err != nil {
		return nil, fmt.Errorf("eval: parse tasks: %w", err)
	}
	seen := map[string]bool{}
	for i, t := range tasks {
		if strings.TrimSpace(t.ID) == "" {
			return nil, fmt.Errorf("eval: task %d: id is required", i)
		}
		if seen[t.ID] {
			return nil, fmt.Errorf("eval: duplicate task id %q", t.ID)
		}
		seen[t.ID] = true
		if strings.TrimSpace(t.Prompt) == "" {
			return nil, fmt.Errorf("eval: task %q: prompt is required", t.ID)
		}
		if len(t.Expect) == 0 {
			return nil, fmt.Errorf("eval: task %q: at least one expectation is required", t.ID)
		}
		for j, exp := range t.Expect {
			if err := validateExpectation(exp); err != nil {
				return nil, fmt.Errorf("eval: task %q expectation %d: %w", t.ID, j, err)
			}
		}
		for j, step := range t.Script {
			for k, tc := range step.ToolCalls {
				if strings.TrimSpace(tc.Name) == "" {
					return nil, fmt.Errorf("eval: task %q script step %d tool call %d: name is required", t.ID, j, k)
				}
				if len(tc.Arguments) > 0 && !json.Valid(tc.Arguments) {
					return nil, fmt.Errorf("eval: task %q script step %d tool call %d: arguments are not valid JSON", t.ID, j, k)
				}
			}
		}
	}
	return tasks, nil
}

func validateExpectation(exp Expectation) error {
	switch exp.Type {
	case ExpectFileExists:
		if exp.Path == "" {
			return fmt.Errorf("file_exists requires path")
		}
	case ExpectFileContains, ExpectFileNotContains:
		if exp.Path == "" {
			return fmt.Errorf("%s requires path", exp.Type)
		}
		if exp.Contains == "" {
			return fmt.Errorf("%s requires contains", exp.Type)
		}
	case ExpectCommand:
		if len(exp.Argv) == 0 || exp.Argv[0] == "" {
			return fmt.Errorf("command requires non-empty argv")
		}
	default:
		return fmt.Errorf("unknown expectation type %q (want %s|%s|%s|%s)",
			exp.Type, ExpectFileExists, ExpectFileContains, ExpectFileNotContains, ExpectCommand)
	}
	return nil
}

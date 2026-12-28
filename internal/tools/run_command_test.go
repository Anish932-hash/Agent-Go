package tools

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/anish932-hash/agent-go/internal/brain"
	"github.com/anish932-hash/agent-go/internal/security"
)

func shellCtx(t *testing.T, policy ShellPolicy) (ToolContext, string) {
	t.Helper()
	base := testCtx(t)
	auditPath := filepath.Join(base.Jail.Root(), ".agent-data", "audit.jsonl")
	base.Audit = security.NewAuditLogger(auditPath)
	return base, auditPath
}

func enabledPolicy() ShellPolicy { return ShellPolicy{Enabled: true} }

func argvJSON(t *testing.T, argv []string, extra map[string]any) json.RawMessage {
	t.Helper()
	m := map[string]any{"argv": argv}
	for k, v := range extra {
		m[k] = v
	}
	data, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func readAudit(t *testing.T, path string) []security.AuditEntry {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var out []security.AuditEntry
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		if line == "" {
			continue
		}
		var e security.AuditEntry
		if err := json.Unmarshal([]byte(line), &e); err != nil {
			t.Fatalf("bad audit line %q: %v", line, err)
		}
		out = append(out, e)
	}
	return out
}

func TestRunCommandGoVetAllowedAndAudited(t *testing.T) {
	ctx, auditPath := shellCtx(t, enabledPolicy())
	writeWorkspaceFile(t, ctx, "go.mod", "module example.com/x\n\ngo 1.27\n")
	writeWorkspaceFile(t, ctx, "x.go", "package x\n\nfunc X() int { return 1 }\n")

	tool := RunCommandTool{Policy: enabledPolicy()}
	out, err := tool.Run(ctx, argvJSON(t, []string{"go", "vet", "./..."}, nil))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "exit_code=0") {
		t.Fatalf("expected exit_code=0, got:\n%s", out)
	}
	entries := readAudit(t, auditPath)
	if len(entries) != 1 || !entries[0].Allowed || entries[0].ExitCode != 0 {
		t.Fatalf("audit entries = %+v", entries)
	}
	if len(entries[0].Argv) != 3 || entries[0].Argv[0] != "go" {
		t.Fatalf("audit argv = %v", entries[0].Argv)
	}
}

func TestRunCommandGoBuildOutputInsideWorkspace(t *testing.T) {
	ctx, _ := shellCtx(t, enabledPolicy())
	writeWorkspaceFile(t, ctx, "go.mod", "module example.com/x\n\ngo 1.27\n")
	writeWorkspaceFile(t, ctx, "main.go", "package main\n\nfunc main() {}\n")

	tool := RunCommandTool{Policy: enabledPolicy()}
	out, err := tool.Run(ctx, argvJSON(t, []string{"go", "build", "-o", "bin/app", "."}, nil))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "exit_code=0") {
		t.Fatalf("build failed:\n%s", out)
	}
	if _, err := os.Stat(filepath.Join(ctx.Jail.Root(), "bin", "app")); err != nil {
		t.Fatalf("expected built binary inside workspace: %v", err)
	}
}

func TestRunCommandGitStatusAllowed(t *testing.T) {
	ctx, _ := shellCtx(t, enabledPolicy())
	root := ctx.Jail.Root()
	for _, args := range [][]string{{"init", "-q"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = root
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Skipf("git unavailable for test setup: %v (%s)", err, out)
		}
	}
	writeWorkspaceFile(t, ctx, "newfile.txt", "hello\n")

	tool := RunCommandTool{Policy: enabledPolicy()}
	out, err := tool.Run(ctx, argvJSON(t, []string{"git", "status", "--short"}, nil))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "exit_code=0") || !strings.Contains(out, "newfile.txt") {
		t.Fatalf("git status output:\n%s", out)
	}
}

func TestRunCommandGofmtWithCwd(t *testing.T) {
	ctx, _ := shellCtx(t, enabledPolicy())
	// Deliberately unformatted file in a subdirectory.
	writeWorkspaceFile(t, ctx, "sub/bad.go", "package sub\n\nfunc Bad( ) int { return 1 }\n")

	tool := RunCommandTool{Policy: enabledPolicy()}
	out, err := tool.Run(ctx, argvJSON(t, []string{"gofmt", "-l", "bad.go"}, map[string]any{"cwd": "sub"}))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "bad.go") {
		t.Fatalf("expected gofmt to list bad.go, got:\n%s", out)
	}
}

func TestRunCommandDeniedCasesAreAudited(t *testing.T) {
	cases := []struct {
		name string
		argv []string
		want string
	}{
		{"shell sh", []string{"sh", "-c", "echo pwned"}, "not allowlisted"},
		{"shell bash", []string{"bash", "-lc", "id"}, "not allowlisted"},
		{"go run", []string{"go", "run", "."}, "not allowed"},
		{"go get", []string{"go", "get", "example.com/x@latest"}, "not allowed"},
		{"go generate", []string{"go", "generate", "./..."}, "not allowed"},
		{"go -exec flag", []string{"go", "build", "-exec", "evilhelper", "."}, "-exec"},
		{"go -mod=mod", []string{"go", "build", "-mod=mod", "."}, "-mod=mod"},
		{"go build -o absolute", []string{"go", "build", "-o", "/tmp/evilbin", "."}, "absolute"},
		{"go build -o escape", []string{"go", "build", "-o", "../evilbin", "."}, "escapes the workspace"},
		{"go vet absolute arg", []string{"go", "vet", "/abs/path"}, "absolute"},
		{"gofmt absolute file", []string{"gofmt", "-w", "/etc/hostname"}, "absolute"},
		{"git -c global", []string{"git", "-c", "core.pager=evil", "log"}, "not allowed"},
		{"git commit", []string{"git", "commit", "-m", "x"}, "not allowed"},
		{"git log --output", []string{"git", "log", "--output=/tmp/x"}, "--output"},
		{"git branch -D", []string{"git", "branch", "-D", "topic"}, "mutates refs"},
		{"path program", []string{"./evil.sh"}, "bare name"},
		{"absolute program", []string{"/usr/bin/echo", "hi"}, "bare name"},
		{"echo not allowlisted", []string{"echo", "hi"}, "not allowlisted"},
		{"empty argv", []string{}, "argv is required"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ctx, auditPath := shellCtx(t, enabledPolicy())
			tool := RunCommandTool{Policy: enabledPolicy()}
			_, err := tool.Run(ctx, argvJSON(t, c.argv, nil))
			if err == nil {
				t.Fatalf("argv %v succeeded, want denial", c.argv)
			}
			if !strings.Contains(err.Error(), c.want) {
				t.Fatalf("error %q does not contain %q", err, c.want)
			}
			entries := readAudit(t, auditPath)
			if len(entries) != 1 || entries[0].Allowed || entries[0].DeniedReason == "" {
				t.Fatalf("expected one denied audit entry, got %+v", entries)
			}
		})
	}
}

func TestRunCommandCwdTraversalDenied(t *testing.T) {
	ctx, _ := shellCtx(t, enabledPolicy())
	tool := RunCommandTool{Policy: enabledPolicy()}
	_, err := tool.Run(ctx, argvJSON(t, []string{"go", "vet", "./..."}, map[string]any{"cwd": "../"}))
	if err == nil || !strings.Contains(err.Error(), "denied") {
		t.Fatalf("cwd traversal err = %v", err)
	}
}

func TestRunCommandDisabledAndNoAuditFailClosed(t *testing.T) {
	ctx, auditPath := shellCtx(t, ShellPolicy{Enabled: false, ExtraAllowlist: []string{"sleep"}})
	tool := RunCommandTool{Policy: ShellPolicy{Enabled: false, ExtraAllowlist: []string{"sleep"}}}
	if _, err := tool.Run(ctx, argvJSON(t, []string{"sleep", "0"}, nil)); err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Fatalf("disabled policy err = %v", err)
	}
	entries := readAudit(t, auditPath)
	if len(entries) != 1 || entries[0].Allowed {
		t.Fatalf("disabled attempt must be audit-logged as denied: %+v", entries)
	}

	// Enabled but no audit logger: must refuse before executing anything.
	ctx2, _ := shellCtx(t, enabledPolicy())
	ctx2.Audit = nil
	tool2 := RunCommandTool{Policy: ShellPolicy{Enabled: true, ExtraAllowlist: []string{"sleep"}}}
	start := time.Now()
	if _, err := tool2.Run(ctx2, argvJSON(t, []string{"sleep", "5"}, nil)); err == nil || !strings.Contains(err.Error(), "audit") {
		t.Fatalf("no-audit err = %v", err)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("command appears to have executed despite missing audit (%v)", elapsed)
	}
}

func TestRunCommandTimeoutKillsProcess(t *testing.T) {
	ctx, auditPath := shellCtx(t, enabledPolicy())
	policy := ShellPolicy{Enabled: true, ExtraAllowlist: []string{"sleep"}}
	tool := RunCommandTool{Policy: policy}

	start := time.Now()
	out, err := tool.Run(ctx, argvJSON(t, []string{"sleep", "10"}, map[string]any{"timeout_seconds": 1}))
	elapsed := time.Since(start)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "timed_out=true") {
		t.Fatalf("expected timed_out=true, got:\n%s", out)
	}
	if elapsed > 6*time.Second {
		t.Fatalf("timeout did not kill promptly (elapsed %v)", elapsed)
	}
	entries := readAudit(t, auditPath)
	if len(entries) != 1 || !entries[0].TimedOut {
		t.Fatalf("audit entries = %+v", entries)
	}
}

func TestRunCommandOutputIsCapped(t *testing.T) {
	ctx, auditPath := shellCtx(t, enabledPolicy())
	policy := ShellPolicy{Enabled: true, ExtraAllowlist: []string{"printf"}}
	tool := RunCommandTool{Policy: policy}

	out, err := tool.Run(ctx, argvJSON(t, []string{"printf", "%100000s", "x"}, nil))
	if err != nil {
		// printf may not exist on every system; treat missing binary as skip.
		if strings.Contains(err.Error(), "not found on PATH") {
			t.Skipf("printf unavailable: %v", err)
		}
		t.Fatal(err)
	}
	if len(out) > 80_000 {
		t.Fatalf("output not capped: %d bytes", len(out))
	}
	if !strings.Contains(out, "output_truncated=true") {
		t.Fatalf("expected truncation marker:\n%.200s", out)
	}
	entries := readAudit(t, auditPath)
	if len(entries) != 1 || !entries[0].Truncated || entries[0].OutputBytes < 100_000 {
		t.Fatalf("audit entries = %+v", entries)
	}
}

func TestRunCommandExtraAllowlistAndRegistryDispatch(t *testing.T) {
	ctx, auditPath := shellCtx(t, enabledPolicy())
	policy := ShellPolicy{Enabled: true, ExtraAllowlist: []string{"echo"}}
	reg := NewRegistry().MustRegister(RunCommandTool{Policy: policy})
	if names := DefaultRegistry().Names(); contains(names, "run_command") {
		t.Fatalf("DefaultRegistry must not include run_command by default: %v", names)
	}
	out, err := reg.Dispatch(ctx, brain.ToolCall{
		ID:        "c1",
		Name:      "run_command",
		Arguments: argvJSON(t, []string{"echo", "api_key=supersecretvalue"}, nil),
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "hello") && !strings.Contains(out, "api_key") {
		t.Fatalf("unexpected echo output:\n%s", out)
	}
	if strings.Contains(out, "supersecretvalue") {
		t.Errorf("secret leaked through dispatch output:\n%s", out)
	}
	entries := readAudit(t, auditPath)
	if len(entries) != 1 || !entries[0].Allowed {
		t.Fatalf("audit entries = %+v", entries)
	}
	if strings.Contains(strings.Join(entries[0].Argv, " "), "supersecretvalue") {
		t.Errorf("secret leaked into audit argv: %v", entries[0].Argv)
	}
}

func TestRunCommandNonZeroExitIsObservation(t *testing.T) {
	ctx, _ := shellCtx(t, enabledPolicy())
	writeWorkspaceFile(t, ctx, "go.mod", "module example.com/x\n\ngo 1.27\n")
	writeWorkspaceFile(t, ctx, "bad.go", "package x\n\nfunc Bad() int { return \"nope\" }\n")

	tool := RunCommandTool{Policy: enabledPolicy()}
	out, err := tool.Run(ctx, argvJSON(t, []string{"go", "build", "./..."}, nil))
	if err != nil {
		t.Fatalf("non-zero exit must be an observation, not a tool error: %v", err)
	}
	if !strings.Contains(out, "exit_code=") || strings.Contains(out, "exit_code=0") {
		t.Fatalf("expected non-zero exit_code in output:\n%s", out)
	}
}

func contains(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}

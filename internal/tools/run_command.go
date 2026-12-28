package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/anish932-hash/agent-go/internal/brain"
	"github.com/anish932-hash/agent-go/internal/security"
)

// Shell execution bounds (ADR-011).
const (
	// DefaultShellTimeoutSeconds applies when neither policy nor the
	// model specifies a timeout.
	DefaultShellTimeoutSeconds = 60
	// MaxShellTimeoutSeconds is the hard cap on any single invocation.
	MaxShellTimeoutSeconds = 600
	// MaxShellOutputBytes caps retained combined stdout/stderr per call.
	MaxShellOutputBytes = 64 << 10
)

// ShellPolicy configures RunCommandTool. It is defense in depth layered on
// top of the registry wiring in main: the tool refuses to run at all when
// Enabled is false, no matter how it was registered.
type ShellPolicy struct {
	// Enabled must be true for any execution.
	Enabled bool
	// ExtraAllowlist names additional bare programs (no paths) the user
	// has explicitly opted into, beyond the built-in go/gofmt/git
	// policies. Allowing an interpreter here effectively allows arbitrary
	// code execution inside the workspace — that is the user's choice,
	// and every invocation is audit-logged.
	ExtraAllowlist []string
	// TimeoutSeconds is the default per-invocation timeout (0 = 60s).
	TimeoutSeconds int
}

func (p ShellPolicy) timeoutSeconds(req int) time.Duration {
	s := p.TimeoutSeconds
	if req > 0 {
		s = req
	}
	if s <= 0 {
		s = DefaultShellTimeoutSeconds
	}
	if s > MaxShellTimeoutSeconds {
		s = MaxShellTimeoutSeconds
	}
	return time.Duration(s) * time.Second
}

func (p ShellPolicy) allowsExtra(prog string) bool {
	for _, name := range p.ExtraAllowlist {
		if name == prog {
			return true
		}
	}
	return false
}

// Built-in subcommand allowlists. Everything else — notably `go run`,
// `go get`, `go generate`, `git commit`, shells and interpreters — is
// denied by default.
var (
	goSubcommands = map[string]bool{
		"build": true, "vet": true, "test": true, "fmt": true, "list": true,
	}
	gitSubcommands = map[string]bool{
		"status": true, "diff": true, "log": true, "show": true,
		"branch": true, "rev-parse": true, "ls-files": true,
	}
	// git flags that write files or invoke external drivers (diff/textconv
	// programs from git config) are denied wherever they appear.
	gitDeniedPrefixes = []string{"--output", "--ext-diff", "--textconv"}
	// go flags that execute arbitrary helper programs.
	goExecFlags = []string{"-exec", "-toolexec"}
)

// RunCommandTool executes allowlisted programs directly (no shell
// interpretation) inside the workspace jail, with sanitized environment,
// hard timeouts, capped output, and mandatory audit logging of every
// invocation — allowed or denied. See ADR-011.
type RunCommandTool struct {
	Policy ShellPolicy
}

// Spec implements Tool.
func (t RunCommandTool) Spec() brain.ToolSpec {
	return brain.ToolSpec{
		Name: "run_command",
		Description: fmt.Sprintf(
			"Run an allowlisted program with explicit argv (no shell: no pipes, redirection, globbing, or variable expansion). "+
				"Allowed programs: %s. The program must be a bare name (no path separators) resolving to a binary outside the workspace; "+
				"arguments must not be absolute paths. Runs inside the workspace with stdin closed, a hard timeout, and output capped at 64 KiB. "+
				"Every invocation, allowed or denied, is written to the audit log. Non-zero exit codes are reported in the output, not as errors.",
			t.allowedSummary()),
		Parameters: schema(`"argv":{"type":"array","items":{"type":"string"},"minItems":1,"description":"Program and arguments, e.g. [\"go\",\"vet\",\"./...\"]"},`+
			`"cwd":{"type":"string","description":"Subdirectory of the workspace to run in (empty = workspace root)"},`+
			`"timeout_seconds":{"type":"integer","minimum":1,"description":"Kill after this many seconds (hard cap 600; default from config)"}`,
			"argv"),
	}
}

func (t RunCommandTool) allowedSummary() string {
	parts := []string{
		"go (build|vet|test|fmt|list)",
		"gofmt",
		"git (status|diff|log|show|branch|rev-parse|ls-files)",
	}
	if len(t.Policy.ExtraAllowlist) > 0 {
		parts = append(parts, "user-allowlisted: "+strings.Join(t.Policy.ExtraAllowlist, ", "))
	}
	return strings.Join(parts, "; ")
}

type runCommandArgs struct {
	Argv           []string `json:"argv"`
	Cwd            string   `json:"cwd"`
	TimeoutSeconds int      `json:"timeout_seconds"`
}

// Run implements Tool. A non-nil error means the call was denied (policy,
// environment, or audit failure); a completed process — whatever its exit
// code — returns its output with a nil error so the loop can react to it.
func (t RunCommandTool) Run(ctx ToolContext, raw json.RawMessage) (string, error) {
	var a runCommandArgs
	if err := decodeArgs(raw, &a); err != nil {
		return "", err
	}

	entry := security.AuditEntry{Tool: "run_command", ExitCode: -1}
	logAudit := func() string {
		if ctx.Audit == nil {
			return "no audit logger configured"
		}
		if err := ctx.Audit.Log(entry); err != nil {
			return err.Error()
		}
		return ""
	}
	deny := func(reason string) (string, error) {
		entry.Allowed = false
		entry.DeniedReason = reason
		if msg := logAudit(); msg != "" {
			reason += " (audit log failed: " + msg + ")"
		}
		return "", fmt.Errorf("run_command: denied: %s", reason)
	}

	if !t.Policy.Enabled {
		return deny("shell tool is disabled (enable shell_enabled in config)")
	}
	if ctx.Audit == nil {
		// Fail closed: never execute a privileged tool unaudited. (This
		// denial itself cannot be logged — there is nowhere to log to.)
		return "", fmt.Errorf("run_command: denied: no audit logger configured (fail-closed: refusing to execute unaudited)")
	}
	if a.TimeoutSeconds < 0 {
		return deny("timeout_seconds must be >= 0")
	}
	if err := validateArgv(a.Argv); err != nil {
		return deny(err.Error())
	}
	entry.Argv = make([]string, len(a.Argv))
	for i, arg := range a.Argv {
		entry.Argv[i] = truncateRunes(arg, 512)
	}

	cwdAbs, err := ctx.Jail.Resolve(a.Cwd)
	if err != nil {
		return deny("cwd: " + err.Error())
	}
	if info, err := os.Stat(cwdAbs); err != nil || !info.IsDir() {
		return deny("cwd is not an existing directory in the workspace")
	}
	entry.Cwd = relTo(ctx.Jail.Root(), cwdAbs)

	if reason := t.checkAllowed(a.Argv, cwdAbs, ctx.Jail.Root()); reason != "" {
		return deny(reason)
	}

	baseCtx := ctx.Context
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	timeout := t.Policy.timeoutSeconds(a.TimeoutSeconds)
	runCtx, cancel := context.WithTimeout(baseCtx, timeout)
	defer cancel()

	cmd := exec.CommandContext(runCtx, a.Argv[0], a.Argv[1:]...)
	cmd.Dir = cwdAbs
	cmd.Stdin = nil // /dev/null: no interactive input, no credential prompts
	out := &cappedWriter{limit: MaxShellOutputBytes}
	cmd.Stdout = out
	cmd.Stderr = out
	cmd.Env = sanitizedEnv(programEnv(a.Argv[0]))
	configureCommandProcess(cmd)

	start := time.Now()
	runErr := cmd.Run()
	duration := time.Since(start)

	timedOut := runCtx.Err() == context.DeadlineExceeded && baseCtx.Err() == nil
	code := 0
	var exitErr *exec.ExitError
	isExitError := errors.As(runErr, &exitErr)
	if runErr != nil {
		if isExitError {
			code = exitErr.ExitCode()
		} else {
			code = -1
		}
	}

	entry.Allowed = true
	entry.ExitCode = code
	entry.TimedOut = timedOut
	entry.DurationMs = duration.Milliseconds()
	entry.OutputBytes = out.Total()
	entry.Truncated = out.Total() > int64(MaxShellOutputBytes)
	if msg := logAudit(); msg != "" {
		return "", fmt.Errorf("run_command: executed exit_code=%d but audit log write failed: %s; output: %s",
			code, msg, truncateRunes(out.String(), 2000))
	}
	if runErr != nil && !isExitError {
		// The process never started (e.g. exec format error, E2BIG): that
		// is a tool failure, not a non-zero-exit observation.
		return "", fmt.Errorf("run_command: failed to start %q: %w", a.Argv[0], runErr)
	}

	var hb strings.Builder
	fmt.Fprintf(&hb, "$ %s (cwd: %s)\n", truncateRunes(security.RedactSecrets(strings.Join(a.Argv, " ")), 500), entry.Cwd)
	fmt.Fprintf(&hb, "exit_code=%d duration_ms=%d", code, duration.Milliseconds())
	if timedOut {
		hb.WriteString(" timed_out=true")
	}
	if entry.Truncated {
		fmt.Fprintf(&hb, " output_truncated=true total_output_bytes=%d", out.Total())
	}
	hb.WriteString("\n")
	if body := out.String(); body != "" {
		hb.WriteString(body)
		if !strings.HasSuffix(body, "\n") {
			hb.WriteString("\n")
		}
	}
	return hb.String(), nil
}

func validateArgv(argv []string) error {
	if len(argv) == 0 {
		return errors.New("argv is required (non-empty array, e.g. [\"go\",\"vet\",\"./...\"])")
	}
	if argv[0] == "" {
		return errors.New("argv[0] (program) must be non-empty")
	}
	for i, arg := range argv {
		if strings.ContainsRune(arg, '\x00') {
			return fmt.Errorf("argv[%d] contains a NUL byte", i)
		}
	}
	return nil
}

// checkAllowed applies the ADR-011 policy and returns "" when the command
// may run, otherwise a human-readable denial reason (fed to the model and
// written to the audit log).
func (t RunCommandTool) checkAllowed(argv []string, cwdAbs, jailRoot string) string {
	prog := argv[0]
	if strings.Contains(prog, "/") {
		return fmt.Sprintf("program %q must be a bare name without path separators", prog)
	}
	resolved, err := exec.LookPath(prog)
	if err != nil {
		return fmt.Sprintf("program %q not found on PATH", prog)
	}
	if abs, err := filepath.Abs(resolved); err == nil {
		if r, err := filepath.EvalSymlinks(abs); err == nil {
			abs = r
		}
		if rel, err := filepath.Rel(jailRoot, abs); err == nil && !escapesRoot(rel) {
			return fmt.Sprintf("program %q resolves inside the workspace (%s); refusing to execute workspace binaries", prog, abs)
		}
	}
	// No absolute paths anywhere in the arguments: every file this tool
	// touches must be reached relative to the jailed working directory.
	for _, arg := range argv[1:] {
		if strings.HasPrefix(arg, "/") {
			return fmt.Sprintf("absolute path arguments are not allowed (%q)", arg)
		}
	}
	switch prog {
	case "go":
		return checkGoArgs(argv[1:], cwdAbs, jailRoot)
	case "gofmt":
		return checkGoFmtArgs(argv[1:], cwdAbs, jailRoot)
	case "git":
		return checkGitArgs(argv[1:])
	default:
		if t.Policy.allowsExtra(prog) {
			return ""
		}
		return fmt.Sprintf("program %q is not allowlisted (allowed: %s)", prog, t.allowedSummary())
	}
}

func checkGoArgs(args []string, cwdAbs, jailRoot string) string {
	if len(args) == 0 {
		return "go requires a subcommand (build|vet|test|fmt|list)"
	}
	if !goSubcommands[args[0]] {
		return fmt.Sprintf("go subcommand %q is not allowed (want build|vet|test|fmt|list)", args[0])
	}
	for i := 1; i < len(args); i++ {
		arg := args[i]
		if arg == "-o" {
			if i+1 >= len(args) {
				return "go -o requires a value"
			}
			if reason := checkOutputArg(args[i+1], cwdAbs, jailRoot); reason != "" {
				return reason
			}
			i++
			continue
		}
		if strings.HasPrefix(arg, "-o=") {
			if reason := checkOutputArg(strings.TrimPrefix(arg, "-o="), cwdAbs, jailRoot); reason != "" {
				return reason
			}
			continue
		}
		for _, bad := range goExecFlags {
			if arg == bad || strings.HasPrefix(arg, bad+"=") {
				return fmt.Sprintf("go flag %q can execute arbitrary programs and is denied", bad)
			}
		}
		if arg == "-mod=mod" {
			return "go flag -mod=mod is denied (go.mod/go.sum are read-only for run_command; use the file tools to change them)"
		}
		if !strings.HasPrefix(arg, "-") && looksLikePathArg(arg) {
			if reason := checkPathArgInside(arg, cwdAbs, jailRoot); reason != "" {
				return reason
			}
		}
	}
	return ""
}

func checkGoFmtArgs(args []string, cwdAbs, jailRoot string) string {
	for _, arg := range args {
		if strings.HasPrefix(arg, "-") {
			continue
		}
		if looksLikePathArg(arg) {
			if reason := checkPathArgInside(arg, cwdAbs, jailRoot); reason != "" {
				return reason
			}
		}
	}
	return ""
}

func checkGitArgs(args []string) string {
	if len(args) == 0 {
		return "git requires a subcommand (status|diff|log|show|branch|rev-parse|ls-files)"
	}
	sub := args[0]
	if !gitSubcommands[sub] {
		return fmt.Sprintf("git subcommand %q is not allowed (global flags like -c/-C and mutating subcommands are denied)", sub)
	}
	rest := args[1:]
	if sub == "branch" {
		for _, arg := range rest {
			switch arg {
			case "-d", "-D", "-m", "-M", "-c", "-C", "--delete", "--move", "--copy":
				return fmt.Sprintf("git branch flag %q mutates refs and is denied in run_command", arg)
			}
		}
	}
	for _, arg := range rest {
		for _, bad := range gitDeniedPrefixes {
			if arg == bad || strings.HasPrefix(arg, bad+"=") {
				return fmt.Sprintf("git flag %q can write files or run external drivers and is denied", bad)
			}
		}
	}
	return ""
}

func looksLikePathArg(arg string) bool {
	return strings.Contains(arg, "/") || strings.HasSuffix(arg, ".go")
}

func escapesRoot(rel string) bool {
	return rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// checkOutputArg validates a `go build -o <value>` target: relative and
// inside the workspace.
func checkOutputArg(v, cwdAbs, jailRoot string) string {
	if v == "" {
		return "go -o output path must be non-empty"
	}
	if filepath.IsAbs(v) {
		return fmt.Sprintf("go -o output path %q must be relative and inside the workspace", v)
	}
	joined := filepath.Clean(filepath.Join(cwdAbs, v))
	if rel, err := filepath.Rel(jailRoot, joined); err != nil || escapesRoot(rel) {
		return fmt.Sprintf("go -o output path %q escapes the workspace", v)
	}
	return ""
}

func checkPathArgInside(arg, cwdAbs, jailRoot string) string {
	joined := filepath.Clean(filepath.Join(cwdAbs, arg))
	if rel, err := filepath.Rel(jailRoot, joined); err != nil || escapesRoot(rel) {
		return fmt.Sprintf("argument %q resolves outside the workspace", arg)
	}
	return ""
}

func relTo(root, p string) string {
	rel, err := filepath.Rel(root, p)
	if err != nil {
		return p
	}
	return rel
}

// programEnv returns per-program environment overrides layered on top of the
// sanitized host environment.
func programEnv(prog string) map[string]string {
	switch prog {
	case "go":
		// Local toolchain only, no module downloads, read-only modules:
		// a run can never fetch code or rewrite go.mod/go.sum.
		return map[string]string{
			"GOTOOLCHAIN":         "local",
			"GOPROXY":             "off",
			"GOFLAGS":             "-mod=readonly",
			"GIT_TERMINAL_PROMPT": "0",
		}
	case "git":
		return map[string]string{
			"GIT_PAGER":           "cat",
			"PAGER":               "cat",
			"GIT_TERMINAL_PROMPT": "0",
		}
	default:
		return map[string]string{"GIT_TERMINAL_PROMPT": "0"}
	}
}

// sanitizedEnv copies the host environment minus variables that would let a
// child redirect tool behavior outside the jail (git dir overrides, dynamic
// linker injection), then applies overrides (later duplicates win in exec).
func sanitizedEnv(overrides map[string]string) []string {
	blocked := map[string]bool{
		"GIT_DIR": true, "GIT_WORK_TREE": true, "GIT_INDEX_FILE": true,
		"GIT_OBJECT_DIRECTORY": true, "GIT_ALTERNATE_OBJECT_DIRECTORIES": true,
		"GIT_COMMON_DIR": true, "GIT_NAMESPACE": true,
		"LD_PRELOAD": true, "LD_LIBRARY_PATH": true, "LD_AUDIT": true,
		"DYLD_INSERT_LIBRARIES": true,
	}
	env := make([]string, 0, len(os.Environ())+len(overrides))
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if blocked[k] {
			continue
		}
		env = append(env, kv)
	}
	for k, v := range overrides {
		env = append(env, k+"="+v)
	}
	return env
}

// cappedWriter retains at most limit bytes while counting everything the
// process wrote, so oversized output is truncated, never buffered unbounded.
type cappedWriter struct {
	mu    sync.Mutex
	buf   bytes.Buffer
	total int64
	limit int
}

func (w *cappedWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.total += int64(len(p))
	if remaining := w.limit - w.buf.Len(); remaining > 0 {
		if len(p) > remaining {
			w.buf.Write(p[:remaining])
		} else {
			w.buf.Write(p)
		}
	}
	return len(p), nil
}

func (w *cappedWriter) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.String()
}

func (w *cappedWriter) Total() int64 {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.total
}

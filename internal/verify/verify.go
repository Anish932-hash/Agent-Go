// Package verify defines completion checks that run after the model stops
// emitting tool calls. An answer is not "done" because the model said so;
// it is done when independent checks pass (or when no checks apply, which is
// reported honestly as unverified rather than faked).
package verify

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/anish932-hash/agent-go/internal/security"
)

// Result is the outcome of a verification pass.
type Result struct {
	OK      bool     `json:"ok"`
	Output  string   `json:"output"`
	Checked []string `json:"checked,omitempty"`
}

// Verifier checks a finished run inside workspace.
type Verifier interface {
	Verify(ctx context.Context, workspace string) (Result, error)
}

// NoopVerifier performs no checks. It must be treated as "unverified",
// never as success — agent.Result carries Verified=false for it.
type NoopVerifier struct{}

// Verify implements Verifier.
func (NoopVerifier) Verify(_ context.Context, _ string) (Result, error) {
	return Result{OK: false, Output: "no verifier configured; result is unverified"}, nil
}

// ChainVerifier runs verifiers in order and stops at the first failure.
type ChainVerifier []Verifier

// Verify implements Verifier. It stops at the first failing check. A check
// that does not apply to this workspace reports itself as "skipped" (see the
// ":skipped" marker in Checked) and does not fail the chain — but if every
// check skips, the chain as a whole has verified nothing and reports
// OK=false, so callers never mistake "nothing ran" for "everything passed"
// (ADR-009).
func (c ChainVerifier) Verify(ctx context.Context, workspace string) (Result, error) {
	combined := Result{OK: true}
	ranAny := false
	for _, v := range c {
		r, err := v.Verify(ctx, workspace)
		if err != nil {
			return Result{OK: false, Output: fmt.Sprintf("verifier error: %v", err)}, nil
		}
		for _, checked := range r.Checked {
			if !strings.Contains(checked, ":skipped") {
				ranAny = true
			}
		}
		combined.Checked = append(combined.Checked, r.Checked...)
		if r.Output != "" {
			if combined.Output != "" {
				combined.Output += "\n"
			}
			combined.Output += r.Output
		}
		if !r.OK {
			combined.OK = false
			return combined, nil
		}
	}
	if len(c) == 0 {
		return Result{OK: false, Output: "no verifiers configured; result is unverified"}, nil
	}
	if !ranAny {
		combined.OK = false
		if combined.Output != "" {
			combined.Output += "\n"
		}
		combined.Output += "no verification checks applied in this workspace; result is unverified"
	}
	combined.Output = security.RedactSecrets(combined.Output)
	return combined, nil
}

// GoBuildVerifier runs `go build ./...` in the workspace when a go.mod is
// present. It invokes the go binary directly (no shell), with a timeout and
// truncated, redacted output. When no go.mod exists it reports "skipped"
// honestly: for a non-Go workspace the check does not apply, so it does not
// fail the chain by itself.
type GoBuildVerifier struct {
	Timeout time.Duration
}

// Verify implements Verifier.
func (v GoBuildVerifier) Verify(ctx context.Context, workspace string) (Result, error) {
	has, err := hasGoMod(workspace)
	if err != nil {
		return Result{}, err
	}
	if !has {
		return Result{OK: true, Checked: []string{"go-build:skipped(no go.mod)"}, Output: "go build skipped: no go.mod in workspace"}, nil
	}
	if failed, ok := goToolchainOK("go-build", "go build"); !ok {
		return failed, nil
	}
	timeout := timeoutOr(v.Timeout, 5*time.Minute)
	out, runErr := runGoCommand(ctx, workspace, timeout, "build", "./...")
	if runErr != nil && out == "" {
		out = runErr.Error()
	}
	return goResult("go-build", "go build", out, runErr), nil
}

func suffix(s string) string {
	if strings.TrimSpace(s) == "" {
		return ""
	}
	return "\n" + s
}

func truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max] + fmt.Sprintf("\n[truncated %d bytes]", len(s)-max)
}

// DefaultChain is the verification chain for a Go workspace, cheapest
// checks first; the chain stops at the first failure. Each step skips
// honestly when it does not apply (no go.mod / no test files), so the chain
// is safe to run in non-Go workspaces — where every step skips and the
// chain overall reports unverified rather than a fabricated pass.
func DefaultChain() ChainVerifier {
	return ChainVerifier{
		GoBuildVerifier{},
		GoVetVerifier{},
		GoTestVerifier{},
	}
}

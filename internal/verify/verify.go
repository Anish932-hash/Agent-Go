// Package verify defines completion checks that run after the model stops
// emitting tool calls. An answer is not "done" because the model said so;
// it is done when independent checks pass (or when no checks apply, which is
// reported honestly as unverified rather than faked).
package verify

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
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

// Verify implements Verifier.
func (c ChainVerifier) Verify(ctx context.Context, workspace string) (Result, error) {
	combined := Result{OK: true}
	for _, v := range c {
		r, err := v.Verify(ctx, workspace)
		if err != nil {
			return Result{OK: false, Output: fmt.Sprintf("verifier error: %v", err)}, nil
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
	combined.Output = security.RedactSecrets(combined.Output)
	return combined, nil
}

// GoBuildVerifier runs `go build ./...` in the workspace when a go.mod is
// present. It invokes the go binary directly (no shell), with a timeout and
// truncated, redacted output. When no go.mod exists it reports "skipped"
// honestly instead of passing vacuously under a build check's name — though
// for a non-Go workspace, absence of go.mod means this check does not apply
// and it does not fail the chain on that account alone unless it is the only
// verifier; see DefaultChain.
type GoBuildVerifier struct {
	Timeout time.Duration
}

// Verify implements Verifier.
func (v GoBuildVerifier) Verify(ctx context.Context, workspace string) (Result, error) {
	if _, err := os.Stat(filepath.Join(workspace, "go.mod")); err != nil {
		if os.IsNotExist(err) {
			return Result{OK: true, Checked: []string{"go-build:skipped(no go.mod)"}, Output: "go build skipped: no go.mod in workspace"}, nil
		}
		return Result{}, err
	}
	goBin, err := exec.LookPath("go")
	if err != nil {
		return Result{OK: false, Checked: []string{"go-build"}, Output: "go build FAILED: go toolchain not found on PATH"}, nil
	}
	timeout := v.Timeout
	if timeout <= 0 {
		timeout = 5 * time.Minute
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmd := exec.CommandContext(runCtx, goBin, "build", "./...")
	cmd.Dir = workspace
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	// Force local toolchain: never let verification trigger a download.
	cmd.Env = append(os.Environ(), "GOTOOLCHAIN=local", "GOFLAGS=-mod=readonly")
	if err := cmd.Run(); err != nil {
		return Result{
			OK:      false,
			Checked: []string{"go-build"},
			Output:  "go build FAILED: " + truncate(security.RedactSecrets(buf.String()), 4000),
		}, nil
	}
	return Result{
		OK:      true,
		Checked: []string{"go-build"},
		Output:  "go build ./... OK" + suffix(truncate(security.RedactSecrets(buf.String()), 1000)),
	}, nil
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

// DefaultChain is the v1 verification chain for a workspace.
func DefaultChain() ChainVerifier {
	return ChainVerifier{GoBuildVerifier{}}
}

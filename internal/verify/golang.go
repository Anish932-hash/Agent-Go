package verify

import (
	"bytes"
	"context"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/anish932-hash/agent-go/internal/security"
)

// Shared helpers for the Go-toolchain verifiers. All of them invoke the go
// binary directly (never a shell), force the local toolchain, forbid module
// downloads during verification, and redact/truncate output.

func hasGoMod(workspace string) (bool, error) {
	if _, err := os.Stat(filepath.Join(workspace, "go.mod")); err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

// goToolchainOK reports whether the go binary is on PATH, expressed as a
// failed Result in the verifier's own vocabulary when it is not.
func goToolchainOK(checkID, label string) (Result, bool) {
	if _, err := exec.LookPath("go"); err != nil {
		return Result{
			OK:      false,
			Checked: []string{checkID},
			Output:  label + " FAILED: go toolchain not found on PATH",
		}, false
	}
	return Result{}, true
}

func timeoutOr(v, def time.Duration) time.Duration {
	if v <= 0 {
		return def
	}
	return v
}

// runGoCommand runs `go <args...>` in workspace and returns its combined
// output. A non-nil error means the command failed (output is still
// returned for reporting). GOTOOLCHAIN=local and GOPROXY=off guarantee
// verification never downloads a toolchain or modules.
func runGoCommand(ctx context.Context, workspace string, timeout time.Duration, args ...string) (string, error) {
	goBin, err := exec.LookPath("go")
	if err != nil {
		return "", err
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmd := exec.CommandContext(runCtx, goBin, args...)
	cmd.Dir = workspace
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	cmd.Env = append(os.Environ(),
		"GOTOOLCHAIN=local",
		"GOFLAGS=-mod=readonly",
		"GOPROXY=off",
	)
	err = cmd.Run()
	return buf.String(), err
}

func goResult(checkID, label, out string, runErr error) Result {
	if runErr != nil {
		return Result{
			OK:      false,
			Checked: []string{checkID},
			Output:  label + " FAILED: " + truncate(security.RedactSecrets(out), 4000),
		}
	}
	return Result{
		OK:      true,
		Checked: []string{checkID},
		Output:  label + " ./... OK" + suffix(truncate(security.RedactSecrets(out), 1000)),
	}
}

// GoVetVerifier runs `go vet ./...` when a go.mod is present.
type GoVetVerifier struct {
	Timeout time.Duration
}

// Verify implements Verifier.
func (v GoVetVerifier) Verify(ctx context.Context, workspace string) (Result, error) {
	has, err := hasGoMod(workspace)
	if err != nil {
		return Result{}, err
	}
	if !has {
		return Result{OK: true, Checked: []string{"go-vet:skipped(no go.mod)"}, Output: "go vet skipped: no go.mod in workspace"}, nil
	}
	if failed, ok := goToolchainOK("go-vet", "go vet"); !ok {
		return failed, nil
	}
	timeout := timeoutOr(v.Timeout, 5*time.Minute)
	out, runErr := runGoCommand(ctx, workspace, timeout, "vet", "./...")
	if runErr != nil && out == "" {
		// e.g. toolchain vanished between LookPath and exec; still a failure,
		// not a verifier error.
		out = runErr.Error()
	}
	return goResult("go-vet", "go vet", out, runErr), nil
}

// GoTestVerifier runs `go test -count=1 ./...` when a go.mod and at least
// one *_test.go file are present. -count=1 disables result caching so the
// check always executes the tests as they are now.
type GoTestVerifier struct {
	Timeout time.Duration
}

// Verify implements Verifier.
func (v GoTestVerifier) Verify(ctx context.Context, workspace string) (Result, error) {
	has, err := hasGoMod(workspace)
	if err != nil {
		return Result{}, err
	}
	if !has {
		return Result{OK: true, Checked: []string{"go-test:skipped(no go.mod)"}, Output: "go test skipped: no go.mod in workspace"}, nil
	}
	if !hasGoTestFiles(workspace) {
		return Result{OK: true, Checked: []string{"go-test:skipped(no test files)"}, Output: "go test skipped: no *_test.go files in workspace"}, nil
	}
	if failed, ok := goToolchainOK("go-test", "go test"); !ok {
		return failed, nil
	}
	timeout := timeoutOr(v.Timeout, 10*time.Minute)
	out, runErr := runGoCommand(ctx, workspace, timeout, "test", "-count=1", "./...")
	if runErr != nil && out == "" {
		out = runErr.Error()
	}
	return goResult("go-test", "go test", out, runErr), nil
}

var testSkipDirs = map[string]bool{
	".git":         true,
	"vendor":       true,
	"node_modules": true,
	"bin":          true,
	".agent-data":  true,
}

func hasGoTestFiles(workspace string) bool {
	found := false
	_ = filepath.WalkDir(workspace, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if testSkipDirs[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(d.Name(), "_test.go") {
			found = true
			return fs.SkipAll
		}
		return nil
	})
	return found
}

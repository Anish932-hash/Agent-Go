package verify

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func moduleDir(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	if _, ok := files["go.mod"]; !ok {
		files["go.mod"] = "module example.com/x\n\ngo 1.27\n"
	}
	for name, content := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func checkedContains(r Result, want string) bool {
	for _, c := range r.Checked {
		if c == want {
			return true
		}
	}
	return false
}

func TestGoVetVerifierPassesValidModule(t *testing.T) {
	dir := moduleDir(t, map[string]string{"x.go": "package x\n\nfunc X() int { return 1 }\n"})
	r, err := GoVetVerifier{}.Verify(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if !r.OK || !checkedContains(r, "go-vet") {
		t.Fatalf("valid module vet = %+v, want OK", r)
	}
}

func TestGoVetVerifierFailsBadPrintf(t *testing.T) {
	dir := moduleDir(t, map[string]string{
		"x.go": "package x\n\nimport \"fmt\"\n\nfunc X() { fmt.Printf(\"%d\", \"not a number\") }\n",
	})
	r, err := GoVetVerifier{}.Verify(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if r.OK || !strings.Contains(r.Output, "FAILED") {
		t.Fatalf("vet-detectable defect passed: %+v", r)
	}
}

func TestGoVetVerifierSkipsWithoutGoMod(t *testing.T) {
	r, err := GoVetVerifier{}.Verify(context.Background(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if !r.OK || !checkedContains(r, "go-vet:skipped(no go.mod)") {
		t.Fatalf("no-go.mod vet = %+v, want OK skipped", r)
	}
}

func TestGoTestVerifierPasses(t *testing.T) {
	dir := moduleDir(t, map[string]string{
		"x.go":      "package x\n\nfunc Add(a, b int) int { return a + b }\n",
		"x_test.go": "package x\n\nimport \"testing\"\n\nfunc TestAdd(t *testing.T) {\n\tif Add(1, 2) != 3 {\n\t\tt.Fatal(\"wrong sum\")\n\t}\n}\n",
	})
	r, err := GoTestVerifier{}.Verify(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if !r.OK || !strings.Contains(r.Output, "go test ./... OK") {
		t.Fatalf("passing tests = %+v, want OK", r)
	}
}

func TestGoTestVerifierFailsFailingTest(t *testing.T) {
	dir := moduleDir(t, map[string]string{
		"x.go":      "package x\n\nfunc Add(a, b int) int { return a - b }\n",
		"x_test.go": "package x\n\nimport \"testing\"\n\nfunc TestAdd(t *testing.T) {\n\tif Add(1, 2) != 3 {\n\t\tt.Fatal(\"wrong sum\")\n\t}\n}\n",
	})
	r, err := GoTestVerifier{}.Verify(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if r.OK || !strings.Contains(r.Output, "FAILED") {
		t.Fatalf("failing test passed verification: %+v", r)
	}
}

func TestGoTestVerifierSkipsWithoutTestFiles(t *testing.T) {
	dir := moduleDir(t, map[string]string{"x.go": "package x\n\nfunc X() int { return 1 }\n"})
	r, err := GoTestVerifier{}.Verify(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if !r.OK || !checkedContains(r, "go-test:skipped(no test files)") {
		t.Fatalf("no-tests = %+v, want OK skipped", r)
	}
}

func TestDefaultChainAllSkippedIsUnverified(t *testing.T) {
	// Empty (non-Go) workspace: every check skips, so the chain must not
	// claim verification (ADR-009).
	r, err := DefaultChain().Verify(context.Background(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if r.OK {
		t.Fatalf("all-skipped chain reported OK: %+v", r)
	}
	if !strings.Contains(r.Output, "no verification checks applied") {
		t.Fatalf("expected unverified explanation, got: %q", r.Output)
	}
}

func TestDefaultChainValidModulePassesAll(t *testing.T) {
	dir := moduleDir(t, map[string]string{
		"x.go":      "package x\n\nfunc Add(a, b int) int { return a + b }\n",
		"x_test.go": "package x\n\nimport \"testing\"\n\nfunc TestAdd(t *testing.T) {\n\tif Add(2, 2) != 4 {\n\t\tt.Fatal(\"wrong sum\")\n\t}\n}\n",
	})
	r, err := DefaultChain().Verify(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if !r.OK {
		t.Fatalf("valid module failed chain: %+v", r)
	}
	for _, want := range []string{"go-build", "go-vet", "go-test"} {
		if !checkedContains(r, want) {
			t.Errorf("chain missing check %q in %+v", want, r.Checked)
		}
	}
}

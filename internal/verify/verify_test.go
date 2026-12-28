package verify

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGoBuildVerifierSkipsWithoutGoMod(t *testing.T) {
	r, err := GoBuildVerifier{}.Verify(context.Background(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if !r.OK || !strings.Contains(r.Output, "skipped") {
		t.Fatalf("result = %+v, want OK skipped", r)
	}
}

func TestGoBuildVerifierPassesValidModule(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/x\n\ngo 1.27\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "x.go"), []byte("package x\n\nfunc X() int { return 1 }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r, err := GoBuildVerifier{}.Verify(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if !r.OK {
		t.Fatalf("valid module failed verification: %+v", r)
	}
}

func TestGoBuildVerifierFailsInvalidModule(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/x\n\ngo 1.27\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "x.go"), []byte("package x\n\nfunc X() int { return \"nope\" }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r, err := GoBuildVerifier{}.Verify(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if r.OK {
		t.Fatalf("invalid module passed verification: %+v", r)
	}
	if !strings.Contains(r.Output, "FAILED") {
		t.Errorf("output should say FAILED: %q", r.Output)
	}
}

func TestNoopVerifierNeverOK(t *testing.T) {
	r, _ := NoopVerifier{}.Verify(context.Background(), ".")
	if r.OK {
		t.Error("NoopVerifier reported OK; it must report unverified")
	}
}

package security

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestJailResolveInside(t *testing.T) {
	root := t.TempDir()
	j, err := NewJail(root)
	if err != nil {
		t.Fatal(err)
	}
	got, err := j.Resolve("a/b.txt")
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(root, "a", "b.txt")
	// TempDir may itself be under a symlinked path on some systems; compare
	// against the jail root rather than the raw temp path.
	want = filepath.Join(j.Root(), "a", "b.txt")
	if got != want {
		t.Fatalf("Resolve = %q, want %q", got, want)
	}
}

func TestJailRejectsTraversal(t *testing.T) {
	j, err := NewJail(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"../escape.txt", "a/../../escape.txt", "/etc/passwd", ".."} {
		if _, err := j.Resolve(p); err == nil {
			t.Errorf("Resolve(%q) succeeded, want error", p)
		}
	}
}

func TestJailRejectsSymlinkEscape(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "link")
	if err := os.Symlink(outside, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	j, err := NewJail(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := j.Resolve("link/secret.txt"); err == nil {
		t.Error("Resolve via symlink to outside succeeded, want error")
	}
}

func TestRedactSecrets(t *testing.T) {
	in := "api_key=sk-1234567890abcdef and Bearer abcdefghijklmnop password: hunter2"
	out := RedactSecrets(in)
	if strings.Contains(out, "sk-1234567890") || strings.Contains(out, "hunter2") || strings.Contains(out, "abcdefghijklmnop") {
		t.Errorf("secrets leaked in %q", out)
	}
	if !strings.Contains(out, "[REDACTED]") {
		t.Errorf("expected redaction marker in %q", out)
	}
}

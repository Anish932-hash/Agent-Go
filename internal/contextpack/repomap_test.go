package contextpack

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeRepoFile(t *testing.T, root, rel, content string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestBuildRepoMapExtractsDecls(t *testing.T) {
	root := t.TempDir()
	writeRepoFile(t, root, "main.go", "package main\n\nconst MaxX = 1\n\nvar DefaultY = 2\n\ntype Config struct{}\n\nfunc main() {}\n")
	writeRepoFile(t, root, "pkg/util.go", "package util\n\nfunc Helper() {}\n")
	writeRepoFile(t, root, "script.py", "class Foo:\n    pass\n\n\ndef bar():\n    pass\n")
	writeRepoFile(t, root, "README.md", "# Project Title\n\nbody\n")

	m := BuildRepoMap(root, 4000)
	for _, want := range []string{
		"Repository map", "main.go", "package main", "type Config", "func main",
		"pkg/util.go", "func Helper", "script.py", "class Foo", "def bar",
		"README.md", "Project Title",
	} {
		if !strings.Contains(m, want) {
			t.Errorf("repo map missing %q:\n%s", want, m)
		}
	}
	if strings.Contains(m, "truncated") {
		t.Errorf("small repo should not truncate:\n%s", m)
	}
}

func TestBuildRepoMapSkipsDirsAndUnknownExts(t *testing.T) {
	root := t.TempDir()
	writeRepoFile(t, root, ".git/hidden.go", "package hidden\n\nfunc Secret() {}\n")
	writeRepoFile(t, root, "vendor/v.go", "package vendor\n\nfunc Vend() {}\n")
	writeRepoFile(t, root, "data.bin", "package bin\n\nfunc Binfunc() {}\n")
	writeRepoFile(t, root, "ok.go", "package ok\n\nfunc Visible() {}\n")

	m := BuildRepoMap(root, 4000)
	if strings.Contains(m, "Secret") || strings.Contains(m, "Vend") || strings.Contains(m, "Binfunc") {
		t.Errorf("skipped files leaked into repo map:\n%s", m)
	}
	if !strings.Contains(m, "func Visible") {
		t.Errorf("visible decl missing:\n%s", m)
	}
}

func TestBuildRepoMapBudgetTruncatesWithFooter(t *testing.T) {
	root := t.TempDir()
	for i := 0; i < 10; i++ {
		writeRepoFile(t, root, "f"+string(rune('a'+i))+".go",
			"package f\n\nfunc Alpha() {}\nfunc Beta() {}\nfunc Gamma() {}\n")
	}
	m := BuildRepoMap(root, 300)
	if !strings.Contains(m, "truncated") {
		t.Fatalf("expected truncation footer:\n%s", m)
	}
	if n := len([]rune(m)); n > 340 {
		t.Fatalf("repo map %d runes exceeds small budget 300 (+slack):\n%s", n, m)
	}
}

func TestBuildRepoMapPrioritizesDeclRichFiles(t *testing.T) {
	root := t.TempDir()
	// Alphabetically-first files with zero declarations...
	for _, name := range []string{"a1.txt", "a2.txt", "a3.txt", "a4.txt", "a5.txt", "a6.txt", "a7.txt", "a8.txt", "a9.txt"} {
		writeRepoFile(t, root, name, "plain text without declarations\n")
	}
	// ...vs a decl-rich file that sorts last alphabetically.
	writeRepoFile(t, root, "zzz.go", "package z\n\nfunc Important() {}\nfunc Also() {}\nfunc Third() {}\n")

	m := BuildRepoMap(root, 260)
	if !strings.Contains(m, "zzz.go") || !strings.Contains(m, "func Important") {
		t.Fatalf("decl-rich zzz.go should win the budget over empty .txt files:\n%s", m)
	}
	if strings.Contains(m, "a9.txt") {
		t.Errorf("budget should have truncated some .txt files:\n%s", m)
	}
}

func TestBuildRepoMapDisabledAndEmpty(t *testing.T) {
	root := t.TempDir()
	writeRepoFile(t, root, "x.go", "package x\n\nfunc X() {}\n")
	if got := BuildRepoMap(root, 0); got != "" {
		t.Errorf("disabled (0) budget = %q, want empty", got)
	}
	if got := BuildRepoMap(t.TempDir(), 4000); got != "" {
		t.Errorf("empty workspace repo map = %q, want empty", got)
	}
	if got := BuildRepoMap(filepath.Join(root, "does-not-exist"), 4000); got != "" {
		t.Errorf("missing workspace repo map = %q, want empty", got)
	}
}

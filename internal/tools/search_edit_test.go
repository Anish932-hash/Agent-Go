package tools

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeWorkspaceFile(t *testing.T, ctx ToolContext, rel, content string) {
	t.Helper()
	abs := filepath.Join(ctx.Workspace, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(abs, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestSearchFilesLiteralCaseInsensitiveByDefault(t *testing.T) {
	ctx := testCtx(t)
	writeWorkspaceFile(t, ctx, "a.txt", "hello World\nfoo\nHELLO again\n")
	out, err := runTool(t, ctx, "search_files", `{"query":"hello"}`)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "a.txt:1:") || !strings.Contains(out, "HELLO again") {
		t.Fatalf("expected lines 1 and 3 to match, got:\n%s", out)
	}
	if strings.Contains(out, "a.txt:2:") {
		t.Errorf("non-matching line included:\n%s", out)
	}
}

func TestSearchFilesCaseSensitive(t *testing.T) {
	ctx := testCtx(t)
	writeWorkspaceFile(t, ctx, "a.txt", "hello\nHELLO\n")
	out, err := runTool(t, ctx, "search_files", `{"query":"hello","case_sensitive":true}`)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "a.txt:1:") || strings.Contains(out, "a.txt:2:") {
		t.Fatalf("case-sensitive search wrong:\n%s", out)
	}
}

func TestSearchFilesRegexAndInvalid(t *testing.T) {
	ctx := testCtx(t)
	writeWorkspaceFile(t, ctx, "a.txt", "foo\nbar\nfooooo\n")
	out, err := runTool(t, ctx, "search_files", `{"query":"^f.o$","regex":true}`)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "a.txt:1: foo") || strings.Contains(out, "a.txt:3:") {
		t.Fatalf("regex search wrong:\n%s", out)
	}
	if _, err := runTool(t, ctx, "search_files", `{"query":"[","regex":true}`); err == nil {
		t.Error("invalid regex accepted, want error")
	}
}

func TestSearchFilesSkipsBinaryAndGit(t *testing.T) {
	ctx := testCtx(t)
	writeWorkspaceFile(t, ctx, ".git/config", "needle-in-git\n")
	writeWorkspaceFile(t, ctx, "bin.dat", "needle\x00binary")
	writeWorkspaceFile(t, ctx, "keep.txt", "nothing here\n")
	out, err := runTool(t, ctx, "search_files", `{"query":"needle"}`)
	if err != nil {
		t.Fatal(err)
	}
	if out != "(no matches)" {
		t.Fatalf("expected (no matches) with binary/.git skipped, got:\n%s", out)
	}
}

func TestSearchFilesRejectsTraversal(t *testing.T) {
	ctx := testCtx(t)
	if _, err := runTool(t, ctx, "search_files", `{"query":"x","path":"../"}`); err == nil {
		t.Error("traversal search path accepted")
	}
	if _, err := runTool(t, ctx, "search_files", `{"query":""}`); err == nil {
		t.Error("empty query accepted")
	}
}

func TestEditFileReplacesExactlyOnce(t *testing.T) {
	ctx := testCtx(t)
	writeWorkspaceFile(t, ctx, "cfg.txt", "a = 1\nb = 2\n")
	out, err := runTool(t, ctx, "edit_file", `{"path":"cfg.txt","old_text":"a = 1","new_text":"a = 42"}`)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "edited cfg.txt") {
		t.Fatalf("unexpected output %q", out)
	}
	got, err := runTool(t, ctx, "read_file", `{"path":"cfg.txt"}`)
	if err != nil || got != "a = 42\nb = 2\n" {
		t.Fatalf("edited content = %q, err=%v", got, err)
	}
	// Atomic edit must not leave temp litter.
	entries, _ := os.ReadDir(ctx.Workspace)
	if len(entries) != 1 {
		t.Errorf("expected exactly cfg.txt left behind, got %v", entries)
	}
}

func TestEditFileNotFoundLeavesFileUnchanged(t *testing.T) {
	ctx := testCtx(t)
	writeWorkspaceFile(t, ctx, "cfg.txt", "a = 1\n")
	if _, err := runTool(t, ctx, "edit_file", `{"path":"cfg.txt","old_text":"zzz","new_text":"q"}`); err == nil {
		t.Fatal("edit with missing old_text succeeded")
	}
	got, _ := runTool(t, ctx, "read_file", `{"path":"cfg.txt"}`)
	if got != "a = 1\n" {
		t.Fatalf("file modified on failed edit: %q", got)
	}
}

func TestEditFileAmbiguousRejected(t *testing.T) {
	ctx := testCtx(t)
	writeWorkspaceFile(t, ctx, "cfg.txt", "x x x\n")
	_, err := runTool(t, ctx, "edit_file", `{"path":"cfg.txt","old_text":"x","new_text":"y"}`)
	if err == nil {
		t.Fatal("ambiguous edit succeeded")
	}
	if !strings.Contains(err.Error(), "3 times") {
		t.Fatalf("error should report occurrence count, got: %v", err)
	}
	got, _ := runTool(t, ctx, "read_file", `{"path":"cfg.txt"}`)
	if got != "x x x\n" {
		t.Fatalf("file modified on ambiguous edit: %q", got)
	}
}

func TestEditFileEmptyNewTextDeletes(t *testing.T) {
	ctx := testCtx(t)
	writeWorkspaceFile(t, ctx, "cfg.txt", "keep\nremove-me\nalso-keep\n")
	if _, err := runTool(t, ctx, "edit_file", `{"path":"cfg.txt","old_text":"remove-me\n","new_text":""}`); err != nil {
		t.Fatal(err)
	}
	got, _ := runTool(t, ctx, "read_file", `{"path":"cfg.txt"}`)
	if got != "keep\nalso-keep\n" {
		t.Fatalf("after deletion = %q", got)
	}
}

func TestEditFileRejectsTraversalAndEmptyOld(t *testing.T) {
	ctx := testCtx(t)
	if _, err := runTool(t, ctx, "edit_file", `{"path":"../evil.txt","old_text":"a","new_text":"b"}`); err == nil {
		t.Error("traversal edit accepted")
	}
	writeWorkspaceFile(t, ctx, "cfg.txt", "data\n")
	if _, err := runTool(t, ctx, "edit_file", `{"path":"cfg.txt","old_text":"","new_text":"b"}`); err == nil {
		t.Error("empty old_text accepted")
	}
}

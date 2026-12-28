package tools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/anish932-hash/agent-go/internal/brain"
	"github.com/anish932-hash/agent-go/internal/security"
)

func testCtx(t *testing.T) ToolContext {
	t.Helper()
	j, err := security.NewJail(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return ToolContext{Context: context.Background(), Jail: j, Workspace: j.Root()}
}

func runTool(t *testing.T, ctx ToolContext, name, args string) (string, error) {
	t.Helper()
	reg := DefaultRegistry()
	return reg.Dispatch(ctx, brain.ToolCall{ID: "c1", Name: name, Arguments: json.RawMessage(args)})
}

func TestWriteThenReadRoundTrip(t *testing.T) {
	ctx := testCtx(t)
	out, err := runTool(t, ctx, "write_file", `{"path":"sub/note.txt","content":"hello agent"}`)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "wrote sub/note.txt") {
		t.Fatalf("unexpected output %q", out)
	}
	got, err := runTool(t, ctx, "read_file", `{"path":"sub/note.txt"}`)
	if err != nil {
		t.Fatal(err)
	}
	if got != "hello agent" {
		t.Fatalf("read = %q", got)
	}
	// No temp-file litter left behind by the atomic write.
	entries, _ := os.ReadDir(filepath.Join(ctx.Workspace, "sub"))
	if len(entries) != 1 {
		t.Errorf("expected exactly note.txt in sub/, got %v", entries)
	}
}

func TestWriteRejectedOutsideWorkspace(t *testing.T) {
	ctx := testCtx(t)
	if _, err := runTool(t, ctx, "write_file", `{"path":"../evil.txt","content":"x"}`); err == nil {
		t.Error("traversal write accepted")
	}
	if _, err := runTool(t, ctx, "read_file", `{"path":"/etc/hostname"}`); err == nil {
		t.Error("absolute outside read accepted")
	}
}

func TestUnknownToolIsError(t *testing.T) {
	ctx := testCtx(t)
	if _, err := runTool(t, ctx, "rm_rf", `{}`); err == nil {
		t.Error("unknown tool accepted")
	}
}

func TestListFiles(t *testing.T) {
	ctx := testCtx(t)
	if _, err := runTool(t, ctx, "write_file", `{"path":"d/f.txt","content":"x"}`); err != nil {
		t.Fatal(err)
	}
	out, err := runTool(t, ctx, "list_files", `{"path":""}`)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "d/") {
		t.Errorf("list output %q missing d/", out)
	}
}

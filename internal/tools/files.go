package tools

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/anish932-hash/agent-go/internal/brain"
)

// MaxReadBytes caps a single read_file observation so a huge file cannot
// blow up the model context in one call.
const MaxReadBytes = 256 << 10

// MaxWriteBytes caps a single write_file payload in v1.
const MaxWriteBytes = 1 << 20

func schema(props string, required ...string) json.RawMessage {
	req := ""
	if len(required) > 0 {
		quoted := make([]string, len(required))
		for i, r := range required {
			quoted[i] = fmt.Sprintf("%q", r)
		}
		req = `,"required":[` + strings.Join(quoted, ",") + `]`
	}
	return json.RawMessage(`{"type":"object","properties":{` + props + `}` + req + `}`)
}

// --- list_files -----------------------------------------------------------

type ListFilesTool struct{}

type listArgs struct {
	Path string `json:"path"`
}

// Spec implements Tool.
func (ListFilesTool) Spec() brain.ToolSpec {
	return brain.ToolSpec{
		Name:        "list_files",
		Description: "List entries in a workspace directory (directories are suffixed with /).",
		Parameters:  schema(`"path":{"type":"string","description":"Directory path relative to the workspace, empty for the root"}`),
	}
}

// Run implements Tool.
func (ListFilesTool) Run(ctx ToolContext, args json.RawMessage) (string, error) {
	var a listArgs
	if err := decodeArgs(args, &a); err != nil {
		return "", err
	}
	dir, err := ctx.Jail.Resolve(a.Path)
	if err != nil {
		return "", err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", fmt.Errorf("list_files: %w", err)
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() {
			name += "/"
		}
		names = append(names, name)
	}
	sort.Strings(names)
	if len(names) == 0 {
		return "(empty directory)", nil
	}
	return strings.Join(names, "\n"), nil
}

// --- read_file ------------------------------------------------------------

type ReadFileTool struct{}

type readArgs struct {
	Path string `json:"path"`
}

// Spec implements Tool.
func (ReadFileTool) Spec() brain.ToolSpec {
	return brain.ToolSpec{
		Name:        "read_file",
		Description: "Read a UTF-8 text file from the workspace. Output is truncated at 256 KiB.",
		Parameters:  schema(`"path":{"type":"string","description":"File path relative to the workspace"}`, "path"),
	}
}

// Run implements Tool.
func (ReadFileTool) Run(ctx ToolContext, args json.RawMessage) (string, error) {
	var a readArgs
	if err := decodeArgs(args, &a); err != nil {
		return "", err
	}
	if strings.TrimSpace(a.Path) == "" {
		return "", fmt.Errorf("read_file: path is required")
	}
	p, err := ctx.Jail.Resolve(a.Path)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(p)
	if err != nil {
		return "", fmt.Errorf("read_file: %w", err)
	}
	if info.IsDir() {
		return "", fmt.Errorf("read_file: %q is a directory (use list_files)", a.Path)
	}
	if info.Size() > MaxReadBytes {
		return "", fmt.Errorf("read_file: %q is %d bytes, over the %d-byte cap", a.Path, info.Size(), MaxReadBytes)
	}
	data, err := os.ReadFile(p) //nolint:gosec // path is jail-resolved above
	if err != nil {
		return "", fmt.Errorf("read_file: %w", err)
	}
	return string(data), nil
}

// --- write_file -----------------------------------------------------------

type WriteFileTool struct{}

type writeArgs struct {
	Path    string `json:"path"`
	Content string `json:"content"`
}

// Spec implements Tool.
func (WriteFileTool) Spec() brain.ToolSpec {
	return brain.ToolSpec{
		Name:        "write_file",
		Description: "Create or overwrite a UTF-8 text file in the workspace, creating parent directories as needed.",
		Parameters: schema(`"path":{"type":"string","description":"File path relative to the workspace"},"content":{"type":"string","description":"Full file content"}`,
			"path", "content"),
	}
}

// Run implements Tool.
func (WriteFileTool) Run(ctx ToolContext, args json.RawMessage) (string, error) {
	var a writeArgs
	if err := decodeArgs(args, &a); err != nil {
		return "", err
	}
	if strings.TrimSpace(a.Path) == "" {
		return "", fmt.Errorf("write_file: path is required")
	}
	if len(a.Content) > MaxWriteBytes {
		return "", fmt.Errorf("write_file: content is %d bytes, over the %d-byte cap", len(a.Content), MaxWriteBytes)
	}
	p, err := ctx.Jail.Resolve(a.Path)
	if err != nil {
		return "", err
	}
	if info, err := os.Stat(p); err == nil && info.IsDir() {
		return "", fmt.Errorf("write_file: %q is a directory", a.Path)
	}
	if err := writeFileAtomic(p, a.Content); err != nil {
		return "", fmt.Errorf("write_file: %w", err)
	}
	return fmt.Sprintf("wrote %s (%d bytes)", a.Path, len(a.Content)), nil
}

// writeFileAtomic writes content to absPath (already jail-resolved),
// creating parent directories as needed. The write is atomic: content lands
// in a temp file in the same directory and is renamed over the target, so a
// crashed/interrupted run never leaves a half-written target file. Shared by
// write_file and edit_file.
func writeFileAtomic(absPath, content string) error {
	dir := filepath.Dir(absPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create parent dirs: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".agent-go-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName) // no-op after a successful rename
	if _, err := tmp.WriteString(content); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, absPath)
}

func decodeArgs(raw json.RawMessage, dst any) error {
	if len(raw) == 0 {
		return nil
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		return fmt.Errorf("tools: invalid arguments: %w", err)
	}
	return nil
}

// DefaultRegistry wires the workspace file tools.
func DefaultRegistry() *Registry {
	return NewRegistry().MustRegister(
		ListFilesTool{},
		ReadFileTool{},
		WriteFileTool{},
		EditFileTool{},
		SearchFilesTool{},
	)
}

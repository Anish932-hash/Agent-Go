package tools

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/anish932-hash/agent-go/internal/brain"
)

// EditFileTool performs a single, exact, uniquely-anchored replacement in a
// workspace file — the smallest edit primitive that cannot silently corrupt
// a file by matching the wrong (or several) locations.
type EditFileTool struct{}

type editArgs struct {
	Path    string `json:"path"`
	OldText string `json:"old_text"`
	// NewText may be empty (also when omitted), which deletes OldText.
	NewText string `json:"new_text"`
}

// Spec implements Tool.
func (EditFileTool) Spec() brain.ToolSpec {
	return brain.ToolSpec{
		Name: "edit_file",
		Description: "Replace exactly one occurrence of old_text with new_text in a workspace file. " +
			"Fails without modifying the file if old_text is not found or occurs more than once " +
			"(include more surrounding context to make it unique). Empty new_text deletes old_text.",
		Parameters: schema(`"path":{"type":"string","description":"File path relative to the workspace"},`+
			`"old_text":{"type":"string","description":"Exact text to replace; must occur exactly once"},`+
			`"new_text":{"type":"string","description":"Replacement text (empty deletes old_text)"}`,
			"path", "old_text"),
	}
}

// Run implements Tool.
func (EditFileTool) Run(ctx ToolContext, args json.RawMessage) (string, error) {
	var a editArgs
	if err := decodeArgs(args, &a); err != nil {
		return "", err
	}
	if strings.TrimSpace(a.Path) == "" {
		return "", fmt.Errorf("edit_file: path is required")
	}
	if a.OldText == "" {
		return "", fmt.Errorf("edit_file: old_text is required and must be non-empty")
	}
	p, err := ctx.Jail.Resolve(a.Path)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(p)
	if err != nil {
		return "", fmt.Errorf("edit_file: %w", err)
	}
	if info.IsDir() {
		return "", fmt.Errorf("edit_file: %q is a directory", a.Path)
	}
	if info.Size() > MaxWriteBytes {
		return "", fmt.Errorf("edit_file: %q is %d bytes, over the %d-byte cap", a.Path, info.Size(), MaxWriteBytes)
	}
	data, err := os.ReadFile(p) //nolint:gosec // path is jail-resolved above
	if err != nil {
		return "", fmt.Errorf("edit_file: %w", err)
	}
	content := string(data)
	switch n := strings.Count(content, a.OldText); {
	case n == 0:
		return "", fmt.Errorf("edit_file: old_text not found in %q", a.Path)
	case n > 1:
		return "", fmt.Errorf("edit_file: old_text occurs %d times in %q; include more surrounding context so it matches exactly once", n, a.Path)
	}
	updated := strings.Replace(content, a.OldText, a.NewText, 1)
	if len(updated) > MaxWriteBytes {
		return "", fmt.Errorf("edit_file: result would be %d bytes, over the %d-byte cap", len(updated), MaxWriteBytes)
	}
	if err := writeFileAtomic(p, updated); err != nil {
		return "", fmt.Errorf("edit_file: %w", err)
	}
	return fmt.Sprintf("edited %s (replaced %d bytes with %d bytes)", a.Path, len(a.OldText), len(a.NewText)), nil
}

// Package security contains the safety primitives every other Agent-Go
// package must go through: workspace jailing for file access and secret
// redaction for anything that reaches logs, events, or model context.
package security

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// ErrOutsideWorkspace is returned when a requested path escapes the jail.
var ErrOutsideWorkspace = errors.New("path escapes workspace")

// Jail resolves user/model-supplied paths strictly inside a root directory.
//
// The jail is lexical first (reject "..", absolute paths outside the root)
// and then, for the portion of the path that already exists on disk,
// symlink-aware: a symlink inside the workspace must not be usable to reach
// files outside it.
type Jail struct {
	root string // absolute, symlink-resolved workspace root
}

// NewJail creates a Jail rooted at dir. dir must exist and be a directory.
func NewJail(dir string) (*Jail, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, fmt.Errorf("security: resolve workspace: %w", err)
	}
	info, err := os.Stat(abs)
	if err != nil {
		return nil, fmt.Errorf("security: workspace: %w", err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("security: workspace %q is not a directory", abs)
	}
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		abs = resolved
	}
	return &Jail{root: abs}, nil
}

// Root returns the absolute workspace root.
func (j *Jail) Root() string { return j.root }

// Resolve maps a user-supplied path to an absolute path inside the jail.
//
// Empty input means the workspace root itself. Absolute paths are accepted
// only if they already lie inside the root; relative paths are interpreted
// relative to the root. The target does not need to exist, but any existing
// ancestor is symlink-resolved before the containment check.
func (j *Jail) Resolve(userPath string) (string, error) {
	userPath = strings.TrimSpace(userPath)
	var candidate string
	if userPath == "" {
		candidate = j.root
	} else if filepath.IsAbs(userPath) {
		candidate = filepath.Clean(userPath)
	} else {
		candidate = filepath.Clean(filepath.Join(j.root, userPath))
	}

	rel, err := filepath.Rel(j.root, candidate)
	if err != nil {
		return "", fmt.Errorf("security: %w: %q", ErrOutsideWorkspace, userPath)
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("security: %w: %q", ErrOutsideWorkspace, userPath)
	}

	// Symlink check on the deepest existing ancestor, then re-join the rest.
	existing := candidate
	rest := []string{}
	for {
		if _, err := os.Lstat(existing); err == nil {
			break
		}
		parent := filepath.Dir(existing)
		if parent == existing {
			break
		}
		rest = append([]string{filepath.Base(existing)}, rest...)
		existing = parent
	}
	if resolved, err := filepath.EvalSymlinks(existing); err == nil {
		checked := resolved
		for _, part := range rest {
			checked = filepath.Join(checked, part)
		}
		rel, err = filepath.Rel(j.root, checked)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return "", fmt.Errorf("security: %w (via symlink): %q", ErrOutsideWorkspace, userPath)
		}
		return checked, nil
	}
	return candidate, nil
}

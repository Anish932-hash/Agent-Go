package contextpack

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// Repo-map budgets (Phase 3). The map is built once per run by walking the
// workspace; these caps bound that walk on very large trees.
const (
	// DefaultRepoMapRunes is the config default for the repo-map section.
	DefaultRepoMapRunes = 4000
	// MaxRepoMapFilesScanned caps files examined while building the map.
	MaxRepoMapFilesScanned = 5000
	// MaxRepoMapFileBytes skips larger files when extracting declarations.
	MaxRepoMapFileBytes = 256 << 10

	maxDeclsShownPerFile = 12
)

// Directories never descended while building the map.
var repoMapSkipDirs = map[string]bool{
	".git": true, ".agent-data": true, "bin": true, "node_modules": true,
	"__pycache__": true, "vendor": true, "dist": true, "build": true, "target": true,
}

// Extensions treated as source/text for declaration extraction.
var repoMapExts = map[string]bool{
	".go": true, ".py": true, ".js": true, ".ts": true, ".tsx": true,
	".jsx": true, ".java": true, ".c": true, ".h": true, ".cpp": true,
	".hpp": true, ".cc": true, ".rs": true, ".md": true, ".json": true,
	".yaml": true, ".yml": true, ".toml": true, ".txt": true, ".sh": true,
	".rb": true, ".php": true,
}

var (
	reGoPackage  = regexp.MustCompile(`^package\s+(\w+)`)
	reGoType     = regexp.MustCompile(`^type\s+(\w+)`)
	reGoFunc     = regexp.MustCompile(`^func\s+(?:\([^)]*\)\s*)?(\w+)`)
	reGoConstVar = regexp.MustCompile(`^(?:const|var)\s+(\w+)`)
	rePyClass    = regexp.MustCompile(`^class\s+(\w+)`)
	rePyDef      = regexp.MustCompile(`^(?:async\s+)?def\s+(\w+)`)
	reHeading    = regexp.MustCompile(`^#{1,3}\s+(.+?)\s*$`)
	reGenericFn  = regexp.MustCompile(`^(?:pub\s+)?(?:fn|func|function|def)\s+(\w+)`)
	reGenericCls = regexp.MustCompile(`^(?:final\s+|abstract\s+)?class\s+(\w+)`)
)

type repoFile struct {
	rel      string
	rendered string
	decls    int
}

// BuildRepoMap renders a compact map of the workspace: one line per source
// file with its line count and top-level declarations, e.g.
//
//	Repository map (files + top-level declarations; verify details with read_file/search_files):
//	internal/agent/agent.go (285 lines): package agent, type Agent, func Run, ...
//
// Selection is budget-driven and deterministic: files with more declarations
// rank first (ties broken by path), the winners are then printed in path
// order, and any truncation is reported in a footer — never silent. Returns ""
// when maxRunes <= 0, the workspace is unreadable, or it contains no
// recognised source files. The map is a hint, not ground truth: declarations
// are extracted by line patterns, so callers must verify with read_file /
// search_files (the header says so).
func BuildRepoMap(workspace string, maxRunes int) string {
	if maxRunes <= 0 || workspace == "" {
		return ""
	}
	const header = "Repository map (files + top-level declarations; verify details with read_file/search_files):"
	if maxRunes <= len([]rune(header)) {
		return truncateRunes(header, maxRunes)
	}

	var files []repoFile
	scanned := 0
	_ = filepath.WalkDir(workspace, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if path != workspace && repoMapSkipDirs[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		if scanned >= MaxRepoMapFilesScanned {
			return fs.SkipAll
		}
		ext := strings.ToLower(filepath.Ext(d.Name()))
		if !repoMapExts[ext] {
			return nil
		}
		info, err := d.Info()
		if err != nil || info.Size() > MaxRepoMapFileBytes {
			return nil
		}
		scanned++
		data, err := os.ReadFile(path) //nolint:gosec // workspace-internal walk
		if err != nil {
			return nil
		}
		rel, err := filepath.Rel(workspace, path)
		if err != nil {
			return nil
		}
		decls := extractDecls(ext, strings.Split(string(data), "\n"))
		lines := 0
		if len(data) > 0 {
			lines = strings.Count(string(data), "\n") + 1
		}
		shown := decls
		suffix := ""
		if len(decls) > maxDeclsShownPerFile {
			shown = decls[:maxDeclsShownPerFile]
			suffix = fmt.Sprintf(" +%d more", len(decls)-maxDeclsShownPerFile)
		}
		rendered := fmt.Sprintf("%s (%d lines)", filepath.ToSlash(rel), lines)
		if len(shown) > 0 {
			rendered += ": " + strings.Join(shown, ", ") + suffix
		}
		files = append(files, repoFile{rel: filepath.ToSlash(rel), rendered: rendered, decls: len(decls)})
		return nil
	})
	if len(files) == 0 {
		return ""
	}

	// Rank by declaration count (desc), then path, so a tight budget keeps
	// the most informative files; print the winners in path order.
	ranked := append([]repoFile(nil), files...)
	sort.Slice(ranked, func(i, j int) bool {
		if ranked[i].decls != ranked[j].decls {
			return ranked[i].decls > ranked[j].decls
		}
		return ranked[i].rel < ranked[j].rel
	})

	budget := maxRunes - len([]rune(header)) - 80 // newlines + footer reserve
	if budget < 0 {
		budget = 0
	}
	var selected []repoFile
	for _, f := range ranked {
		n := len([]rune(f.rendered)) + 1
		if n <= budget {
			selected = append(selected, f)
			budget -= n
		}
	}
	sort.Slice(selected, func(i, j int) bool { return selected[i].rel < selected[j].rel })

	out := []string{header}
	for _, f := range selected {
		out = append(out, f.rendered)
	}
	if len(selected) < len(files) {
		out = append(out, fmt.Sprintf("[repo map truncated: showing %d of %d files within %d-rune budget]", len(selected), len(files), maxRunes))
	}
	return strings.Join(out, "\n")
}

func extractDecls(ext string, lines []string) []string {
	var decls []string
	for _, line := range lines {
		switch ext {
		case ".go":
			if m := reGoPackage.FindStringSubmatch(line); m != nil {
				decls = append(decls, "package "+m[1])
			} else if m := reGoFunc.FindStringSubmatch(line); m != nil {
				decls = append(decls, "func "+m[1])
			} else if m := reGoType.FindStringSubmatch(line); m != nil {
				decls = append(decls, "type "+m[1])
			} else if m := reGoConstVar.FindStringSubmatch(line); m != nil {
				decls = append(decls, m[1])
			}
		case ".py":
			if m := rePyClass.FindStringSubmatch(line); m != nil {
				decls = append(decls, "class "+m[1])
			} else if m := rePyDef.FindStringSubmatch(line); m != nil {
				decls = append(decls, "def "+m[1])
			}
		case ".md":
			if m := reHeading.FindStringSubmatch(line); m != nil {
				decls = append(decls, truncateRunes(m[1], 60))
			}
		default:
			if m := reGenericCls.FindStringSubmatch(line); m != nil {
				decls = append(decls, "class "+m[1])
			} else if m := reGenericFn.FindStringSubmatch(line); m != nil {
				decls = append(decls, m[1])
			}
		}
	}
	return decls
}

func truncateRunes(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "…"
}

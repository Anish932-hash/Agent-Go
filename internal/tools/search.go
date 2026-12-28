package tools

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/anish932-hash/agent-go/internal/brain"
)

// Search bounds: a single search_files call must never flood the model
// context or spend unbounded time walking a huge tree.
const (
	// MaxSearchMatches caps reported matches per call.
	MaxSearchMatches = 100
	// MaxSearchFiles caps files examined per call.
	MaxSearchFiles = 5000
	// MaxSearchFileBytes skips files larger than this (1 MiB).
	MaxSearchFileBytes = 1 << 20

	maxSearchLineRunes = 300
)

// searchSkipDirs are directory names never descended into during search:
// VCS/metadata, agent state, build output, and dependency caches.
var searchSkipDirs = map[string]bool{
	".git":         true,
	".agent-data":  true,
	"bin":          true,
	"node_modules": true,
	"__pycache__":  true,
}

// SearchFilesTool searches workspace text files for a literal string or a
// regular expression, one match per line.
type SearchFilesTool struct{}

type searchArgs struct {
	Query         string `json:"query"`
	Path          string `json:"path"`
	Regex         bool   `json:"regex"`
	CaseSensitive bool   `json:"case_sensitive"`
}

// Spec implements Tool.
func (SearchFilesTool) Spec() brain.ToolSpec {
	return brain.ToolSpec{
		Name: "search_files",
		Description: "Search text files in the workspace for a query string (literal by default; set regex=true for a regular expression). " +
			"Returns up to 100 matches as path:line:content. Binary files, files over 1 MiB, and .git/build/cache directories are skipped.",
		Parameters: schema(`"query":{"type":"string","description":"Text (or regular expression) to search for"},`+
			`"path":{"type":"string","description":"File or directory to search, relative to the workspace (empty = whole workspace)"},`+
			`"regex":{"type":"boolean","description":"Treat query as a regular expression (default false)"},`+
			`"case_sensitive":{"type":"boolean","description":"Match case-sensitively (default false)"}`,
			"query"),
	}
}

// Run implements Tool.
func (SearchFilesTool) Run(ctx ToolContext, args json.RawMessage) (string, error) {
	var a searchArgs
	if err := decodeArgs(args, &a); err != nil {
		return "", err
	}
	if a.Query == "" {
		return "", fmt.Errorf("search_files: query is required")
	}

	var matchLine func(string) bool
	if a.Regex {
		if len(a.Query) > 512 {
			return "", fmt.Errorf("search_files: regex of %d bytes exceeds the 512-byte cap", len(a.Query))
		}
		pattern := a.Query
		if !a.CaseSensitive {
			pattern = "(?i)" + pattern
		}
		re, err := regexp.Compile(pattern)
		if err != nil {
			return "", fmt.Errorf("search_files: invalid regex: %w", err)
		}
		matchLine = re.MatchString
	} else {
		needle := a.Query
		if !a.CaseSensitive {
			needle = strings.ToLower(needle)
		}
		matchLine = func(line string) bool {
			if !a.CaseSensitive {
				line = strings.ToLower(line)
			}
			return strings.Contains(line, needle)
		}
	}

	root, err := ctx.Jail.Resolve(a.Path)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(root)
	if err != nil {
		return "", fmt.Errorf("search_files: %w", err)
	}

	var matches []string
	skipped := 0
	filesExamined := 0
	truncated := false

	searchOne := func(absPath string) {
		if truncated || filesExamined >= MaxSearchFiles {
			truncated = true
			return
		}
		fi, err := os.Stat(absPath)
		if err != nil || !fi.Mode().IsRegular() {
			return
		}
		if fi.Size() > MaxSearchFileBytes {
			skipped++
			return
		}
		filesExamined++
		data, err := os.ReadFile(absPath) //nolint:gosec // path is jail-resolved above
		if err != nil {
			return
		}
		if isBinary(data) {
			skipped++
			return
		}
		rel, err := filepath.Rel(ctx.Jail.Root(), absPath)
		if err != nil {
			rel = absPath
		}
		for i, line := range strings.Split(string(data), "\n") {
			line = strings.TrimSuffix(line, "\r")
			if matchLine(line) {
				matches = append(matches, fmt.Sprintf("%s:%d: %s", rel, i+1, truncateRunes(line, maxSearchLineRunes)))
				if len(matches) >= MaxSearchMatches {
					truncated = true
					return
				}
			}
		}
	}

	if !info.IsDir() {
		searchOne(root)
	} else {
		walkErr := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil // unreadable entries are skipped, not fatal
			}
			if d.IsDir() {
				if path != root && searchSkipDirs[d.Name()] {
					return filepath.SkipDir
				}
				return nil
			}
			if d.Type()&fs.ModeSymlink != 0 {
				return nil // never follow symlinks out of the searched tree
			}
			searchOne(path)
			if truncated {
				return filepath.SkipAll
			}
			return nil
		})
		if walkErr != nil {
			return "", fmt.Errorf("search_files: walk: %w", walkErr)
		}
	}

	if len(matches) == 0 {
		return "(no matches)", nil
	}
	notes := []string{}
	if truncated {
		notes = append(notes, fmt.Sprintf("[search stopped early: match cap %d, file cap %d]", MaxSearchMatches, MaxSearchFiles))
	}
	if skipped > 0 {
		notes = append(notes, fmt.Sprintf("[skipped %d binary/oversized files]", skipped))
	}
	return strings.Join(matches, "\n") + suffixLines(notes), nil
}

func isBinary(data []byte) bool {
	n := len(data)
	if n > 8192 {
		n = 8192
	}
	return bytes.IndexByte(data[:n], 0) >= 0
}

func truncateRunes(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "…"
}

func suffixLines(notes []string) string {
	if len(notes) == 0 {
		return ""
	}
	return "\n" + strings.Join(notes, "\n")
}

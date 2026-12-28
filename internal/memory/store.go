package memory

import (
	"errors"
	"path/filepath"
	"strings"
)

// ErrSQLiteUnavailable is returned when a SQLite-backed store is requested
// from a build without cgo (see sqlite_nocgo.go). Rebuild with
// CGO_ENABLED=1, or use a JSON file / in-memory store instead.
var ErrSQLiteUnavailable = errors.New("memory: sqlite store unavailable in this build (requires cgo; rebuild with CGO_ENABLED=1)")

// IsSQLitePath reports whether path selects the SQLite backend: the
// :memory: special case or a .db/.sqlite/.sqlite3 suffix (case-insensitive).
func IsSQLitePath(path string) bool {
	if path == ":memory:" {
		return true
	}
	switch strings.ToLower(filepath.Ext(path)) {
	case ".db", ".sqlite", ".sqlite3":
		return true
	}
	return false
}

// BackendName names the backend Open would select for path, without opening
// anything (safe for `doctor`-style diagnostics).
func BackendName(path string) string {
	switch {
	case path == "":
		return "in-memory"
	case IsSQLitePath(path):
		return "sqlite"
	default:
		return "json-file"
	}
}

// Open selects a Store backend from path:
//
//	""                          -> in-memory (ephemeral)
//	*.db / *.sqlite / *.sqlite3 -> SQLite file (or :memory:)
//	anything else               -> JSON file
//
// Callers that get a *SQLiteStore back should Close it when done (it
// implements io.Closer); the other backends need no closing.
func Open(path string) (Store, error) {
	if path == "" {
		return NewMemStore(), nil
	}
	if IsSQLitePath(path) {
		return NewSQLiteStore(path)
	}
	return NewJSONFileStore(path), nil
}

//go:build cgo

package memory

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"time"

	// The SQLite driver import is deliberately isolated to this single file.
	// Phase 2 uses mattn/go-sqlite3 because this sandbox cannot reach
	// modernc.org / proxy.golang.org / gitlab (modernc.org/libc has no
	// GitHub mirror). Swapping to the pure-Go driver later means changing
	// this import and sqliteDriverName — no other code changes (ADR-010).
	_ "github.com/mattn/go-sqlite3"
)

const sqliteDriverName = "sqlite3"

// sqliteSchemaVersion is stamped into PRAGMA user_version.
const sqliteSchemaVersion = 1

const sqliteSchema = `
CREATE TABLE IF NOT EXISTS episodes (
	id           TEXT PRIMARY KEY,
	task         TEXT NOT NULL,
	final_answer TEXT NOT NULL DEFAULT '',
	tool_calls   INTEGER NOT NULL DEFAULT 0,
	verified     INTEGER NOT NULL DEFAULT 0,
	created_at   TEXT NOT NULL
)`

// SQLiteStore is a Store backed by a local SQLite database file (embedded,
// no server). It is safe for concurrent use; database/sql serializes access
// through a single connection, which also matches SQLite's single-writer
// model.
type SQLiteStore struct {
	Path string
	db   *sql.DB
}

// NewSQLiteStore opens (creating if needed) the SQLite store at path.
// ":memory:" gives a private in-memory database. The parent directory is
// created if missing. Call Close when done.
func NewSQLiteStore(path string) (*SQLiteStore, error) {
	if path != ":memory:" {
		if dir := filepath.Dir(path); dir != "" && dir != "." {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return nil, fmt.Errorf("memory: sqlite create dir: %w", err)
			}
		}
	}
	dsn := path
	if path != ":memory:" {
		dsn = path + "?_busy_timeout=5000"
	}
	db, err := sql.Open(sqliteDriverName, dsn)
	if err != nil {
		return nil, fmt.Errorf("memory: sqlite open: %w", err)
	}
	// One open connection: avoids SQLITE_BUSY between pooled connections and
	// keeps ":memory:" databases consistent (a second connection would see
	// a fresh empty database).
	db.SetMaxOpenConns(1)
	if err := db.Ping(); err != nil {
		db.Close()
		return nil, fmt.Errorf("memory: sqlite ping: %w", err)
	}
	if _, err := db.Exec(sqliteSchema); err != nil {
		db.Close()
		return nil, fmt.Errorf("memory: sqlite schema: %w", err)
	}
	var version int
	if err := db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		db.Close()
		return nil, fmt.Errorf("memory: sqlite read schema version: %w", err)
	}
	switch {
	case version == 0:
		if _, err := db.Exec(fmt.Sprintf("PRAGMA user_version = %d", sqliteSchemaVersion)); err != nil {
			db.Close()
			return nil, fmt.Errorf("memory: sqlite stamp schema version: %w", err)
		}
	case version > sqliteSchemaVersion:
		db.Close()
		return nil, fmt.Errorf("memory: sqlite schema version %d is newer than supported %d", version, sqliteSchemaVersion)
	}
	return &SQLiteStore{Path: path, db: db}, nil
}

// Close releases the underlying database handle.
func (s *SQLiteStore) Close() error {
	if s.db == nil {
		return nil
	}
	return s.db.Close()
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// Save implements Store.
func (s *SQLiteStore) Save(ctx context.Context, ep Episode) error {
	if ep.ID == "" {
		ep.ID = NewID()
	}
	if ep.CreatedAt.IsZero() {
		ep.CreatedAt = time.Now().UTC()
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO episodes (id, task, final_answer, tool_calls, verified, created_at)
		VALUES (?, ?, ?, ?, ?, ?)`,
		ep.ID, ep.Task, ep.FinalAnswer, ep.ToolCalls, boolToInt(ep.Verified),
		ep.CreatedAt.Format(time.RFC3339Nano))
	if err != nil {
		return fmt.Errorf("memory: sqlite save: %w", err)
	}
	return nil
}

// Recent implements Store, newest first (created_at DESC, insertion order
// breaks ties). n <= 0 returns all episodes.
func (s *SQLiteStore) Recent(ctx context.Context, n int) ([]Episode, error) {
	limit := -1
	if n > 0 {
		limit = n
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, task, final_answer, tool_calls, verified, created_at
		FROM episodes
		ORDER BY created_at DESC, rowid DESC
		LIMIT ?`, limit)
	if err != nil {
		return nil, fmt.Errorf("memory: sqlite recent: %w", err)
	}
	defer rows.Close()

	out := []Episode{}
	for rows.Next() {
		var ep Episode
		var verified int
		var createdAt string
		if err := rows.Scan(&ep.ID, &ep.Task, &ep.FinalAnswer, &ep.ToolCalls, &verified, &createdAt); err != nil {
			return nil, fmt.Errorf("memory: sqlite scan: %w", err)
		}
		ep.Verified = verified != 0
		ep.CreatedAt = parseTime(createdAt)
		out = append(out, ep)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("memory: sqlite rows: %w", err)
	}
	return out, nil
}

func parseTime(s string) time.Time {
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t
	}
	return time.Time{}
}

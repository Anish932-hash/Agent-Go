package security

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// AuditEntry is one append-only audit record (JSON Lines). Entries are
// written for privileged operations whether they were allowed or denied, so
// the log shows attempted as well as executed actions. Argv and the denial
// reason are secret-redacted before writing.
type AuditEntry struct {
	Timestamp    time.Time `json:"ts"`
	Tool         string    `json:"tool"`
	Argv         []string  `json:"argv,omitempty"`
	Cwd          string    `json:"cwd,omitempty"`
	Allowed      bool      `json:"allowed"`
	DeniedReason string    `json:"denied_reason,omitempty"`
	ExitCode     int       `json:"exit_code"`
	TimedOut     bool      `json:"timed_out,omitempty"`
	DurationMs   int64     `json:"duration_ms"`
	OutputBytes  int64     `json:"output_bytes,omitempty"`
	Truncated    bool      `json:"truncated,omitempty"`
}

// AuditLogger appends AuditEntries to a JSONL file (mode 0600, parent
// directories created on first use). It is safe for concurrent use.
type AuditLogger struct {
	Path string

	mu sync.Mutex
}

// NewAuditLogger returns a logger appending to path.
func NewAuditLogger(path string) *AuditLogger { return &AuditLogger{Path: path} }

// Log appends one entry. The timestamp is filled in (UTC) when zero.
func (l *AuditLogger) Log(e AuditEntry) error {
	if l == nil || l.Path == "" {
		return fmt.Errorf("security: audit logger not configured")
	}
	if e.Timestamp.IsZero() {
		e.Timestamp = time.Now().UTC()
	}
	if len(e.Argv) > 0 {
		redacted := make([]string, len(e.Argv))
		for i, a := range e.Argv {
			redacted[i] = RedactSecrets(a)
		}
		e.Argv = redacted
	}
	e.DeniedReason = RedactSecrets(e.DeniedReason)

	l.mu.Lock()
	defer l.mu.Unlock()
	if dir := filepath.Dir(l.Path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("security: audit create dir: %w", err)
		}
	}
	f, err := os.OpenFile(l.Path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("security: audit open: %w", err)
	}
	defer f.Close()
	if err := json.NewEncoder(f).Encode(e); err != nil {
		return fmt.Errorf("security: audit write: %w", err)
	}
	return nil
}

// Package memory is the episodic-memory seam: what the agent remembers
// about past runs. The interface is the contract; storage backends are
// replaceable (in-memory for tests, JSON file, and SQLite — see store.go
// for backend selection and research/ARCHITECTURE_DECISIONS.md ADR-005/010).
package memory

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

// Episode is one remembered agent run.
type Episode struct {
	ID          string    `json:"id"`
	Task        string    `json:"task"`
	FinalAnswer string    `json:"final_answer"`
	ToolCalls   int       `json:"tool_calls"`
	Verified    bool      `json:"verified"`
	CreatedAt   time.Time `json:"created_at"`
}

// Store persists and recalls episodes.
type Store interface {
	Save(ctx context.Context, ep Episode) error
	Recent(ctx context.Context, n int) ([]Episode, error)
}

// NewID returns a random hex episode ID.
func NewID() string {
	var b [12]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("ep-%d", time.Now().UnixNano())
	}
	return "ep-" + hex.EncodeToString(b[:])
}

// --- in-memory store ------------------------------------------------------

// MemStore is a mutex-guarded in-memory Store (tests, ephemeral runs).
type MemStore struct {
	mu       sync.Mutex
	episodes []Episode
}

// NewMemStore returns an empty in-memory store.
func NewMemStore() *MemStore { return &MemStore{} }

// Save implements Store.
func (s *MemStore) Save(_ context.Context, ep Episode) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if ep.ID == "" {
		ep.ID = NewID()
	}
	if ep.CreatedAt.IsZero() {
		ep.CreatedAt = time.Now().UTC()
	}
	s.episodes = append(s.episodes, ep)
	return nil
}

// Recent implements Store, newest first.
func (s *MemStore) Recent(_ context.Context, n int) ([]Episode, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := append([]Episode(nil), s.episodes...)
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	if n > 0 && len(out) > n {
		out = out[:n]
	}
	return out, nil
}

// --- JSON file store ------------------------------------------------------

// JSONFileStore persists episodes as a JSON array file. Writes are atomic
// (temp file + rename in the same directory).
type JSONFileStore struct {
	Path string

	mu       sync.Mutex
	loaded   bool
	episodes []Episode
}

// NewJSONFileStore returns a file-backed store. The file is created lazily
// on first Save; a missing file reads as an empty store.
func NewJSONFileStore(path string) *JSONFileStore { return &JSONFileStore{Path: path} }

func (s *JSONFileStore) loadLocked() error {
	if s.loaded {
		return nil
	}
	s.loaded = true
	data, err := os.ReadFile(s.Path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("memory: read %s: %w", s.Path, err)
	}
	if len(data) == 0 {
		return nil
	}
	if err := json.Unmarshal(data, &s.episodes); err != nil {
		return fmt.Errorf("memory: parse %s: %w", s.Path, err)
	}
	return nil
}

func (s *JSONFileStore) flushLocked() error {
	dir := filepath.Dir(s.Path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("memory: create dir: %w", err)
	}
	data, err := json.MarshalIndent(s.episodes, "", "  ")
	if err != nil {
		return fmt.Errorf("memory: marshal: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".memory-*")
	if err != nil {
		return fmt.Errorf("memory: %w", err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return fmt.Errorf("memory: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("memory: %w", err)
	}
	if err := os.Rename(tmpName, s.Path); err != nil {
		return fmt.Errorf("memory: rename: %w", err)
	}
	return nil
}

// Save implements Store.
func (s *JSONFileStore) Save(_ context.Context, ep Episode) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.loadLocked(); err != nil {
		return err
	}
	if ep.ID == "" {
		ep.ID = NewID()
	}
	if ep.CreatedAt.IsZero() {
		ep.CreatedAt = time.Now().UTC()
	}
	s.episodes = append(s.episodes, ep)
	return s.flushLocked()
}

// Recent implements Store, newest first.
func (s *JSONFileStore) Recent(_ context.Context, n int) ([]Episode, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.loadLocked(); err != nil {
		return nil, err
	}
	out := append([]Episode(nil), s.episodes...)
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	if n > 0 && len(out) > n {
		out = out[:n]
	}
	return out, nil
}

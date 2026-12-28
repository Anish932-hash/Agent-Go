//go:build !cgo

package memory

import (
	"context"
	"fmt"
)

// SQLiteStore is a stub for CGO_ENABLED=0 builds: the type and methods exist
// so signatures using it compile identically in both build modes, but
// NewSQLiteStore always fails with ErrSQLiteUnavailable, so no usable
// instance can be constructed. See ErrSQLiteUnavailable.
type SQLiteStore struct {
	Path string
}

// NewSQLiteStore implements the cgo-build constructor's signature and
// always fails with ErrSQLiteUnavailable.
func NewSQLiteStore(path string) (*SQLiteStore, error) {
	return nil, fmt.Errorf("%w: %s", ErrSQLiteUnavailable, path)
}

// Save implements Store (unreachable in practice: construction always fails).
func (s *SQLiteStore) Save(_ context.Context, _ Episode) error {
	return ErrSQLiteUnavailable
}

// Recent implements Store (unreachable in practice: construction always fails).
func (s *SQLiteStore) Recent(_ context.Context, _ int) ([]Episode, error) {
	return nil, ErrSQLiteUnavailable
}

// Close implements io.Closer for signature parity with the cgo build.
func (s *SQLiteStore) Close() error { return nil }

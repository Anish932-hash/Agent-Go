//go:build cgo

package memory

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestSQLiteStoreRoundTripAndReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "memory.db")
	s, err := NewSQLiteStore(path)
	if err != nil {
		t.Fatal(err)
	}
	base := time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)
	if err := s.Save(context.Background(), Episode{ID: "ep-old", Task: "old task", ToolCalls: 2, CreatedAt: base}); err != nil {
		t.Fatal(err)
	}
	if err := s.Save(context.Background(), Episode{ID: "ep-new", Task: "new task", FinalAnswer: "done", ToolCalls: 5, Verified: true, CreatedAt: base.Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	// Reopen: data must persist across store instances (it is on disk).
	s2, err := NewSQLiteStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	got, err := s2.Recent(context.Background(), 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("Recent returned %d episodes, want 2: %+v", len(got), got)
	}
	if got[0].ID != "ep-new" || got[0].Task != "new task" || !got[0].Verified || got[0].ToolCalls != 5 {
		t.Fatalf("newest episode wrong: %+v", got[0])
	}
	if !got[0].CreatedAt.Equal(base.Add(time.Hour)) {
		t.Fatalf("created_at round-trip = %v, want %v", got[0].CreatedAt, base.Add(time.Hour))
	}
	if got[1].ID != "ep-old" {
		t.Fatalf("oldest episode wrong: %+v", got[1])
	}
}

func TestSQLiteStoreRecentLimit(t *testing.T) {
	s, err := NewSQLiteStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for i := 0; i < 3; i++ {
		ep := Episode{Task: "task", CreatedAt: time.Now().UTC().Add(time.Duration(i) * time.Minute)}
		if err := s.Save(context.Background(), ep); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.Recent(context.Background(), 2)
	if err != nil || len(got) != 2 {
		t.Fatalf("Recent(2) = %d episodes, err=%v", len(got), err)
	}
}

func TestSQLiteStoreDuplicateIDRejected(t *testing.T) {
	s, err := NewSQLiteStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ep := Episode{ID: "dup", Task: "x"}
	if err := s.Save(context.Background(), ep); err != nil {
		t.Fatal(err)
	}
	if err := s.Save(context.Background(), ep); err == nil {
		t.Error("duplicate ID save succeeded, want error")
	}
}

func TestOpenFactorySelectsSQLite(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := st.(*SQLiteStore); !ok {
		t.Fatalf("Open(.db) = %T, want *SQLiteStore", st)
	}
	st.(*SQLiteStore).Close()
}

package memory

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestMemStoreRecentNewestFirst(t *testing.T) {
	s := NewMemStore()
	now := time.Now().UTC()
	_ = s.Save(context.Background(), Episode{Task: "old", CreatedAt: now.Add(-time.Hour)})
	_ = s.Save(context.Background(), Episode{Task: "new", CreatedAt: now})
	got, err := s.Recent(context.Background(), 1)
	if err != nil || len(got) != 1 || got[0].Task != "new" {
		t.Fatalf("Recent = %+v, err=%v", got, err)
	}
}

func TestJSONFileStoreRoundTrip(t *testing.T) {
	p := filepath.Join(t.TempDir(), "mem", "memory.json")
	s := NewJSONFileStore(p)
	if err := s.Save(context.Background(), Episode{Task: "persist me"}); err != nil {
		t.Fatal(err)
	}
	// A fresh store over the same path must see the saved episode.
	got, err := NewJSONFileStore(p).Recent(context.Background(), 0)
	if err != nil || len(got) != 1 || got[0].Task != "persist me" || got[0].ID == "" {
		t.Fatalf("round trip = %+v, err=%v", got, err)
	}
}

package memory

import (
	"context"
	"path/filepath"
	"testing"
)

func TestIsSQLitePathAndBackendName(t *testing.T) {
	cases := []struct {
		path    string
		isSQL   bool
		backend string
	}{
		{"", false, "in-memory"},
		{":memory:", true, "sqlite"},
		{"memory.db", true, "sqlite"},
		{"a/b/MEMORY.DB", true, "sqlite"},
		{"m.sqlite", true, "sqlite"},
		{"m.sqlite3", true, "sqlite"},
		{"memory.json", false, "json-file"},
		{".agent-data/memory.json", false, "json-file"},
	}
	for _, c := range cases {
		if got := IsSQLitePath(c.path); got != c.isSQL {
			t.Errorf("IsSQLitePath(%q) = %v, want %v", c.path, got, c.isSQL)
		}
		if got := BackendName(c.path); got != c.backend {
			t.Errorf("BackendName(%q) = %q, want %q", c.path, got, c.backend)
		}
	}
}

func TestOpenEmptyAndJSON(t *testing.T) {
	st, err := Open("")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := st.(*MemStore); !ok {
		t.Fatalf("Open(\"\") = %T, want *MemStore", st)
	}

	jp := filepath.Join(t.TempDir(), "memory.json")
	st, err = Open(jp)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := st.(*JSONFileStore); !ok {
		t.Fatalf("Open(.json) = %T, want *JSONFileStore", st)
	}
	if err := st.Save(context.Background(), Episode{Task: "via factory"}); err != nil {
		t.Fatal(err)
	}
	got, err := st.Recent(context.Background(), 0)
	if err != nil || len(got) != 1 || got[0].Task != "via factory" {
		t.Fatalf("factory JSON store round-trip = %+v, err=%v", got, err)
	}
}

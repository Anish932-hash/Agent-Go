package contextpack

import (
	"strings"
	"testing"

	"github.com/anish932-hash/agent-go/internal/brain"
)

func TestPackKeepsSystemAndNewest(t *testing.T) {
	msgs := []brain.Message{
		{Role: brain.RoleSystem, Content: "sys"},
		{Role: brain.RoleUser, Content: strings.Repeat("a", 100)},
		{Role: brain.RoleUser, Content: strings.Repeat("b", 100)},
		{Role: brain.RoleUser, Content: "latest"},
	}
	packed, dropped := Pack(msgs, 200)
	if dropped == 0 {
		t.Fatal("expected some messages dropped")
	}
	if packed[0].Role != brain.RoleSystem {
		t.Errorf("system message lost: %+v", packed)
	}
	if packed[len(packed)-1].Content != "latest" {
		t.Errorf("newest message lost: %+v", packed)
	}
}

func TestPackNoTrimWhenWithinBudget(t *testing.T) {
	msgs := []brain.Message{{Role: brain.RoleUser, Content: "hi"}}
	packed, dropped := Pack(msgs, DefaultMaxRunes)
	if dropped != 0 || len(packed) != 1 {
		t.Fatalf("packed=%+v dropped=%d", packed, dropped)
	}
}

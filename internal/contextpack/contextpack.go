// Package contextpack prepares model context within a budget.
//
// v1 strategy (deliberately simple, see research notes): always keep the
// system prompt and the most recent messages, drop the oldest non-system
// messages first, and report what was dropped so callers can log it rather
// than lose it silently. Summarisation-based compaction is a later phase.
package contextpack

import (
	"github.com/anish932-hash/agent-go/internal/brain"
)

// DefaultMaxRunes is the default context budget in runes (~tokens x 4 used
// as a cheap, provider-independent proxy; refine per-model later).
const DefaultMaxRunes = 120_000

// Size returns the rough rune size of a message list.
func Size(msgs []brain.Message) int {
	n := 0
	for _, m := range msgs {
		n += len([]rune(m.Content)) + len([]rune(m.ToolCallID)) + 16
	}
	return n
}

// Pack trims msgs to fit maxRunes, dropping oldest non-system messages first
// while preserving order. It returns the packed list and how many messages
// were dropped. System messages (role "system") are never dropped; if the
// system messages alone exceed the budget they are returned as-is (callers
// own prompt size) with dropped == 0 for them.
func Pack(msgs []brain.Message, maxRunes int) ([]brain.Message, int) {
	if maxRunes <= 0 || Size(msgs) <= maxRunes {
		return msgs, 0
	}
	kept := append([]brain.Message(nil), msgs...)
	dropped := 0
	for Size(kept) > maxRunes {
		idx := -1
		for i, m := range kept {
			if m.Role != brain.RoleSystem {
				idx = i
				break
			}
		}
		if idx < 0 {
			break
		}
		kept = append(kept[:idx], kept[idx+1:]...)
		dropped++
	}
	return kept, dropped
}

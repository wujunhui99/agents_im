package model

import (
	"strconv"
	"strings"
	"testing"
)

// TestBuildInsertStatesQuery pins the lazy-state insert shape: one multi-row
// INSERT whose every row hard-codes last_read_seq = 0, and ON CONFLICT DO
// NOTHING so an existing row is never rewritten.
func TestBuildInsertStatesQuery(t *testing.T) {
	query := buildInsertStatesQuery(2)
	for _, fragment := range []string{
		"insert into user_conversation_states (account_id, conversation_id, last_read_seq, visible_start_seq)",
		"values ($1, $2, 0, $3), ($4, $5, 0, $6)",
		"on conflict (account_id, conversation_id) do nothing",
	} {
		if !strings.Contains(query, fragment) {
			t.Fatalf("buildInsertStatesQuery(2) missing %q:\n%s", fragment, query)
		}
	}
	if strings.Contains(query, "do update") {
		t.Fatalf("insert must never update an existing row:\n%s", query)
	}
}

// TestBuildInsertStatesQueryPlaceholders guards the generated placeholder
// arithmetic for a larger batch (the model chunks at stateInsertChunkRows).
func TestBuildInsertStatesQueryPlaceholders(t *testing.T) {
	query := buildInsertStatesQuery(stateInsertChunkRows)
	if !strings.Contains(query, "($1, $2, 0, $3)") {
		t.Fatalf("first row placeholders wrong:\n%s", query)
	}
	last := stateInsertChunkRows * 3
	wantLast := "($" + strconv.Itoa(last-2) + ", $" + strconv.Itoa(last-1) + ", 0, $" + strconv.Itoa(last) + ")"
	if !strings.Contains(query, wantLast) {
		t.Fatalf("last row placeholders missing %q", wantLast)
	}
}

// TestAdvanceReadSeqQuery pins the sender read-advance statement: monotonic
// greatest(...) is what makes a replayed batch idempotent.
func TestAdvanceReadSeqQuery(t *testing.T) {
	for _, fragment := range []string{
		"update user_conversation_states",
		"set last_read_seq = greatest(last_read_seq, $3)",
		"where account_id = $1 and conversation_id = $2",
	} {
		if !strings.Contains(advanceReadSeqQuery, fragment) {
			t.Fatalf("advanceReadSeqQuery missing %q:\n%s", fragment, advanceReadSeqQuery)
		}
	}
}

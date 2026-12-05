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

// TestStateInsertChunks pins the row cap of one INSERT statement: a batch at or
// below stateInsertChunkRows is one statement, a larger batch is split into
// bounded chunks inside the same transaction (never one statement over the
// bind-parameter limit, never one statement per row).
func TestStateInsertChunks(t *testing.T) {
	cases := []struct {
		rows      int
		wantSizes []int
	}{
		{rows: 0, wantSizes: nil},
		{rows: 1, wantSizes: []int{1}},
		{rows: stateInsertChunkRows, wantSizes: []int{stateInsertChunkRows}},
		{rows: stateInsertChunkRows + 1, wantSizes: []int{stateInsertChunkRows, 1}},
		{rows: stateInsertChunkRows*2 + 2000, wantSizes: []int{stateInsertChunkRows, stateInsertChunkRows, 2000}},
	}
	for _, tc := range cases {
		rows := make([]StateInsert, tc.rows)
		chunks := stateInsertChunks(rows)
		if len(chunks) != len(tc.wantSizes) {
			t.Fatalf("%d rows split into %d statements, want %d", tc.rows, len(chunks), len(tc.wantSizes))
		}
		total := 0
		for i, chunk := range chunks {
			if len(chunk) != tc.wantSizes[i] {
				t.Fatalf("%d rows: chunk %d has %d rows, want %d", tc.rows, i, len(chunk), tc.wantSizes[i])
			}
			if len(chunk) > stateInsertChunkRows {
				t.Fatalf("%d rows: chunk %d has %d rows, over the %d cap", tc.rows, i, len(chunk), stateInsertChunkRows)
			}
			total += len(chunk)
		}
		if total != tc.rows {
			t.Fatalf("%d rows: chunks carry %d rows", tc.rows, total)
		}
	}
}

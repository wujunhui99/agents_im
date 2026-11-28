package model

import (
	"strings"
	"testing"
)

// TestUpsertStateQuery pins the merged statement shape: one INSERT writes BOTH
// last_read_seq and visible_start_seq, and the single ON CONFLICT advances the
// read pointer only when $5 (ReadAdvanceSeq) carries a sender read. A pure
// visible row passes 0 and therefore never rewinds/advances last_read_seq.
func TestUpsertStateQuery(t *testing.T) {
	for _, fragment := range []string{
		"insert into user_conversation_states (account_id, conversation_id, last_read_seq, visible_start_seq)",
		"values ($1, $2, $3, $4)",
		"on conflict (account_id, conversation_id) do update",
		"when $5::bigint > 0 then greatest(user_conversation_states.last_read_seq, $5::bigint)",
	} {
		if !strings.Contains(upsertStateQuery, fragment) {
			t.Fatalf("upsertStateQuery missing %q:\n%s", fragment, upsertStateQuery)
		}
	}
}

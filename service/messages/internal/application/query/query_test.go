package query_test

import (
	"context"
	"errors"
	"testing"

	"github.com/wujunhui99/agents_im/service/messages/internal/application/query"
	domainerrors "github.com/wujunhui99/agents_im/service/messages/internal/domain/errors"
	domainmodel "github.com/wujunhui99/agents_im/service/messages/internal/domain/model"
)

const testConversationID = "single:usr_alice:usr_bob"

func mustConversationID(t *testing.T) domainmodel.ConversationID {
	t.Helper()
	conversationID, err := domainmodel.ParseConversationID(testConversationID)
	if err != nil {
		t.Fatalf("ParseConversationID: %v", err)
	}
	return conversationID
}

// TestListMessagesClampsToUserVisibleWindow proves the read path only asks storage
// for the user's visible window: to_seq is capped by the conversation's max seq,
// from_seq by visible_start_seq + 1.
func TestListMessagesClampsToUserVisibleWindow(t *testing.T) {
	conversationID := mustConversationID(t)
	states := &fakeStates{
		states: map[string]domainmodel.ConversationState{
			testConversationID: {ConversationID: conversationID, MaxSeq: 9},
		},
		bounds: map[string]domainmodel.VisibleBounds{
			testConversationID: {MaxSeq: 9, VisibleStartSeq: 4},
		},
	}
	messages := &fakeMessages{page: domainmodel.MessagePage{
		Messages: []*domainmodel.Message{{Seq: 5}},
		IsEnd:    true,
		NextSeq:  6,
	}}
	handler := query.NewListMessagesHandler(query.ListMessagesDeps{
		Messages: messages,
		States:   states,
		Access:   &fakeAccess{},
	})

	result, err := handler.Handle(context.Background(), query.ListMessagesQuery{
		UserID:         "usr_alice",
		ConversationID: testConversationID,
		FromSeq:        1,
		ToSeq:          0,
		Limit:          50,
	})
	if err != nil {
		t.Fatalf("Handle: %v", err)
	}
	if result.NextSeq != 6 || !result.IsEnd || len(result.Messages) != 1 {
		t.Fatalf("result = %+v", result)
	}
	calls, from, to, max, limit, order := messages.snapshot()
	if calls != 1 {
		t.Fatalf("ListRange calls = %d", calls)
	}
	if from != 5 || to != 9 || max != 9 || limit != 50 || order != domainmodel.OrderAsc {
		t.Fatalf("ListRange(from=%d,to=%d,max=%d,limit=%d,order=%v), want 5/9/9/50/asc", from, to, max, limit, order)
	}
	if states.repairCalls != 2 {
		t.Fatalf("repair calls = %d, want 2 (state load + boundary read)", states.repairCalls)
	}
}

func TestListMessagesRequiresAccess(t *testing.T) {
	states := &fakeStates{}
	messages := &fakeMessages{}
	access := &fakeAccess{err: domainerrors.Forbidden("caller is not a conversation participant")}
	handler := query.NewListMessagesHandler(query.ListMessagesDeps{Messages: messages, States: states, Access: access})

	_, err := handler.Handle(context.Background(), query.ListMessagesQuery{UserID: "usr_mallory", ConversationID: testConversationID})
	if err == nil || domainerrors.CodeOf(err) != domainerrors.CodeForbidden {
		t.Fatalf("err = %v, want forbidden", err)
	}
	if calls, _, _, _, _, _ := messages.snapshot(); calls != 0 {
		t.Fatal("forbidden pull must not read messages")
	}
}

func TestListMessagesMapsMissingConversation(t *testing.T) {
	states := &fakeStates{} // no state rows
	handler := query.NewListMessagesHandler(query.ListMessagesDeps{
		Messages: &fakeMessages{},
		States:   states,
		Access:   &fakeAccess{},
	})
	_, err := handler.Handle(context.Background(), query.ListMessagesQuery{UserID: "usr_alice", ConversationID: testConversationID})
	if err == nil || err.Error() != "conversation not found" || !errors.Is(err, domainerrors.ErrNotFound) {
		t.Fatalf("err = %v, want conversation not found", err)
	}
}

// TestConversationSeqsFiltersUnreadableConversations covers the reconnect-sync
// path: an explicit id list is authorised per conversation; an empty list loads
// all the user's conversations and drops the unreadable ones.
func TestConversationSeqsFiltersUnreadableConversations(t *testing.T) {
	firstID := mustConversationID(t)
	secondID, err := domainmodel.ParseConversationID("group:grp_1")
	if err != nil {
		t.Fatalf("ParseConversationID: %v", err)
	}
	states := &fakeStates{
		listed: []domainmodel.ConversationID{firstID, secondID},
		states: map[string]domainmodel.ConversationState{
			firstID.String():  {ConversationID: firstID, MaxSeq: 3, HasReadSeq: 3},
			secondID.String(): {ConversationID: secondID, MaxSeq: 7, HasReadSeq: 2, UnreadCount: 5},
		},
	}
	access := &fakeAccess{denied: map[string]bool{secondID.String(): true}}
	handler := query.NewConversationSeqsHandler(query.ConversationSeqsDeps{States: states, Access: access})

	result, err := handler.Handle(context.Background(), query.ConversationSeqsQuery{UserID: "usr_alice"})
	if err != nil {
		t.Fatalf("Handle: %v", err)
	}
	if len(result.States) != 1 || result.States[0].ConversationID != firstID {
		t.Fatalf("states = %+v, want only the readable conversation", result.States)
	}

	// An explicit list is strict: a denied conversation surfaces as an error.
	_, err = handler.Handle(context.Background(), query.ConversationSeqsQuery{
		UserID:          "usr_alice",
		ConversationIDs: []string{secondID.String()},
	})
	if err == nil || domainerrors.CodeOf(err) != domainerrors.CodeForbidden {
		t.Fatalf("explicit denied id err = %v, want forbidden", err)
	}
}

// TestConversationSeqsLoadsStatesInOneBatch proves the reconnect-sync path does
// one grouped state query for a multi-conversation request instead of a
// QueryState call per conversation (N+1).
func TestConversationSeqsLoadsStatesInOneBatch(t *testing.T) {
	firstID := mustConversationID(t)
	secondID, err := domainmodel.ParseConversationID("group:grp_2")
	if err != nil {
		t.Fatalf("ParseConversationID: %v", err)
	}
	states := &fakeStates{
		states: map[string]domainmodel.ConversationState{
			firstID.String():  {ConversationID: firstID, MaxSeq: 3, HasReadSeq: 1, UnreadCount: 2},
			secondID.String(): {ConversationID: secondID, MaxSeq: 7, HasReadSeq: 4, UnreadCount: 3},
		},
	}
	handler := query.NewConversationSeqsHandler(query.ConversationSeqsDeps{States: states, Access: &fakeAccess{}})

	result, err := handler.Handle(context.Background(), query.ConversationSeqsQuery{
		UserID:          "usr_alice",
		ConversationIDs: []string{secondID.String(), firstID.String()},
	})
	if err != nil {
		t.Fatalf("Handle: %v", err)
	}
	if states.batchCalls != 1 || states.queryCalls != 0 {
		t.Fatalf("state reads = batch:%d single:%d, want batch:1 single:0", states.batchCalls, states.queryCalls)
	}
	if len(result.States) != 2 || result.States[0].ConversationID != secondID || result.States[1].ConversationID != firstID {
		t.Fatalf("states = %+v, want the requested order", result.States)
	}
	if result.States[0].UnreadCount != 3 || result.States[1].UnreadCount != 2 {
		t.Fatalf("unread counts = %d/%d, want 3/2", result.States[0].UnreadCount, result.States[1].UnreadCount)
	}
}

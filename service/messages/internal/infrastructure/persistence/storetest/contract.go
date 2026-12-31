// Package storetest contains the backend-agnostic repository contract.
//
// One suite runs against every implementation of the three repository ports
// (Postgres, Redis, memory), so a semantic drift between backends fails here
// rather than in a benchmark. The suite only uses the public repository
// interfaces plus the documented error values; backend-specific features
// (SeqAllocator, Lua, cleanup) have their own tests.
package storetest

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wujunhui99/agents_im/service/messages/internal/application/port"
	domainerrors "github.com/wujunhui99/agents_im/service/messages/internal/domain/errors"
	domainmodel "github.com/wujunhui99/agents_im/service/messages/internal/domain/model"
	"github.com/wujunhui99/agents_im/service/messages/internal/pipeline"
)

// Run executes the full contract against the store returned by newStore. Each
// subtest gets a fresh store (and therefore a fresh isolated data set).
func Run(t *testing.T, newStore func(t *testing.T) port.Store) {
	t.Helper()
	t.Run("AppendIdempotencyAndRange", func(t *testing.T) { testAppendIdempotencyAndRange(t, newStore(t)) })
	t.Run("AppendBatch", func(t *testing.T) { testAppendBatch(t, newStore(t)) })
	t.Run("SeqContiguousUnderConcurrency", func(t *testing.T) { testSeqContiguous(t, newStore(t)) })
	t.Run("ConversationProjections", func(t *testing.T) { testConversationProjections(t, newStore(t)) })
	t.Run("StateProjections", func(t *testing.T) { testStateProjections(t, newStore(t)) })
	t.Run("DeferredStateApplier", func(t *testing.T) { testDeferredStateApplier(t, newStore(t)) })
}

func testAppendIdempotencyAndRange(t *testing.T, store port.Store) {
	ctx := context.Background()
	conv := NewSingleConversation(t, "append")
	messages := store.Messages()
	baseline, err := messages.Count(ctx)
	if err != nil {
		t.Fatalf("Count(baseline): %v", err)
	}

	first := NewTextMessage(t, conv, NextMessageID(), "client-1", "hello")
	appended, err := messages.Append(ctx, first, conv)
	if err != nil {
		t.Fatalf("Append(first): %v", err)
	}
	if appended.Deduplicated {
		t.Fatal("first append must not be deduplicated")
	}
	if appended.Message.Seq != 1 {
		t.Fatalf("first seq = %d, want 1", appended.Message.Seq)
	}
	if appended.Message.ServerReceivedAt.IsZero() {
		t.Fatal("stored message must carry server_received_at")
	}
	if got := appended.Message.Content.ClientValue(); got != "hello" {
		t.Fatalf("content = %q, want hello", got)
	}

	// Same payload hash, different message id: the original committed row wins.
	replay := NewTextMessage(t, conv, NextMessageID(), "client-1", "hello")
	replayed, err := messages.Append(ctx, replay, conv)
	if err != nil {
		t.Fatalf("Append(replay): %v", err)
	}
	if !replayed.Deduplicated || replayed.Message.Seq != 1 || replayed.Message.ID != appended.Message.ID {
		t.Fatalf("replay = dedup:%v seq:%d id:%d, want dedup:true seq:1 id:%d",
			replayed.Deduplicated, replayed.Message.Seq, replayed.Message.ID, appended.Message.ID)
	}

	// Same key, different payload: idempotency conflict.
	conflicting := NewTextMessage(t, conv, NextMessageID(), "client-1", "different")
	if _, err := messages.Append(ctx, conflicting, conv); !isIdempotentConflict(err) {
		t.Fatalf("conflicting replay err = %v, want ErrIdempotentConflict", err)
	}

	second := NewTextMessage(t, conv, NextMessageID(), "client-2", "world")
	appendedSecond, err := messages.Append(ctx, second, conv)
	if err != nil {
		t.Fatalf("Append(second): %v", err)
	}
	if appendedSecond.Message.Seq != 2 {
		t.Fatalf("second seq = %d, want 2", appendedSecond.Message.Seq)
	}

	// Ascending page.
	page, err := messages.ListRange(ctx, conv.ID, 1, 2, 2, 10, domainmodel.OrderAsc)
	if err != nil {
		t.Fatalf("ListRange(asc): %v", err)
	}
	if len(page.Messages) != 2 || page.Messages[0].Seq != 1 || page.Messages[1].Seq != 2 {
		t.Fatalf("asc page = %+v", page)
	}
	if !page.IsEnd {
		t.Fatal("full asc page must be the end")
	}
	if page.NextSeq != 3 {
		t.Fatalf("asc next seq = %d, want 3", page.NextSeq)
	}
	if got := page.Messages[0].Content.ClientValue(); got != "hello" {
		t.Fatalf("stored content = %q, want hello", got)
	}

	// Descending page.
	desc, err := messages.ListRange(ctx, conv.ID, 1, 2, 2, 10, domainmodel.OrderDesc)
	if err != nil {
		t.Fatalf("ListRange(desc): %v", err)
	}
	if len(desc.Messages) != 2 || desc.Messages[0].Seq != 2 || desc.Messages[1].Seq != 1 {
		t.Fatalf("desc page = %+v", desc)
	}

	// Limited page reports the continuation cursor.
	limited, err := messages.ListRange(ctx, conv.ID, 1, 0, 2, 1, domainmodel.OrderAsc)
	if err != nil {
		t.Fatalf("ListRange(limited): %v", err)
	}
	if len(limited.Messages) != 1 || limited.IsEnd || limited.NextSeq != 2 {
		t.Fatalf("limited page = %+v", limited)
	}

	// Empty range.
	empty, err := messages.ListRange(ctx, conv.ID, 5, 0, 2, 10, domainmodel.OrderAsc)
	if err != nil {
		t.Fatalf("ListRange(empty): %v", err)
	}
	if len(empty.Messages) != 0 || !empty.IsEnd || empty.NextSeq != 5 {
		t.Fatalf("empty page = %+v", empty)
	}

	count, err := messages.Count(ctx)
	if err != nil {
		t.Fatalf("Count: %v", err)
	}
	if count-baseline != 2 {
		t.Fatalf("message count delta = %d, want 2 (baseline %d)", count-baseline, baseline)
	}

	found, err := messages.FindBySenderClient(ctx, first.SenderID, "client-1")
	if err != nil {
		t.Fatalf("FindBySenderClient: %v", err)
	}
	if found.Seq != 1 || found.ID != appended.Message.ID {
		t.Fatalf("found = seq:%d id:%d, want seq:1 id:%d", found.Seq, found.ID, appended.Message.ID)
	}
	if _, err := messages.FindBySenderClient(ctx, first.SenderID, "missing"); !domainerrors.IsNotFound(err) {
		t.Fatalf("FindBySenderClient(missing) err = %v, want not found", err)
	}
}

func testAppendBatch(t *testing.T, store port.Store) {
	ctx := context.Background()
	conv := NewSingleConversation(t, "batch")
	messages := store.Messages()
	baseline, err := messages.Count(ctx)
	if err != nil {
		t.Fatalf("Count(baseline): %v", err)
	}

	batch := []*domainmodel.Message{
		NewTextMessage(t, conv, NextMessageID(), "batch-1", "one"),
		NewTextMessage(t, conv, NextMessageID(), "batch-2", "two"),
		NewTextMessage(t, conv, NextMessageID(), "batch-3", "three"),
	}
	results, err := messages.AppendBatch(ctx, batch, conv)
	if err != nil {
		t.Fatalf("AppendBatch: %v", err)
	}
	if len(results) != len(batch) {
		t.Fatalf("results = %d, want %d", len(results), len(batch))
	}
	for i, result := range results {
		if result.Deduplicated {
			t.Fatalf("result[%d] unexpectedly deduplicated", i)
		}
		if result.Message.Seq != domainmodel.Seq(i+1) {
			t.Fatalf("result[%d] seq = %d, want %d", i, result.Message.Seq, i+1)
		}
	}

	// Replaying the batch returns the original rows without writing.
	replayed, err := messages.AppendBatch(ctx, batch, conv)
	if err != nil {
		t.Fatalf("AppendBatch(replay): %v", err)
	}
	for i, result := range replayed {
		if !result.Deduplicated || result.Message.Seq != domainmodel.Seq(i+1) {
			t.Fatalf("replay[%d] = dedup:%v seq:%d, want dedup:true seq:%d",
				i, result.Deduplicated, result.Message.Seq, i+1)
		}
	}
	count, err := messages.Count(ctx)
	if err != nil {
		t.Fatalf("Count after replay: %v", err)
	}
	if count-baseline != 3 {
		t.Fatalf("count delta after replay = %d, want 3 (baseline %d)", count-baseline, baseline)
	}

	// A duplicate inside one batch shares its leader's row.
	leader := NewTextMessage(t, conv, NextMessageID(), "dup-in-batch", "dup")
	duplicate := NewTextMessage(t, conv, NextMessageID(), "dup-in-batch", "dup")
	results, err = messages.AppendBatch(ctx, []*domainmodel.Message{leader, duplicate}, conv)
	if err != nil {
		t.Fatalf("AppendBatch(dup in batch): %v", err)
	}
	if results[0].Deduplicated || results[0].Message.Seq != 4 {
		t.Fatalf("leader = dedup:%v seq:%d, want dedup:false seq:4", results[0].Deduplicated, results[0].Message.Seq)
	}
	if !results[1].Deduplicated || results[1].Message.Seq != 4 {
		t.Fatalf("duplicate = dedup:%v seq:%d, want dedup:true seq:4", results[1].Deduplicated, results[1].Message.Seq)
	}

	// The duplicate-in-batch pair added exactly one row.
	count, err = messages.Count(ctx)
	if err != nil {
		t.Fatalf("Count after dup-in-batch: %v", err)
	}
	if count-baseline != 4 {
		t.Fatalf("count delta after dup-in-batch = %d, want 4", count-baseline)
	}

	// A batch carrying an existing key with a different payload conflicts; the
	// error class must match a single-message Append.
	conflictBatch := []*domainmodel.Message{
		NewTextMessage(t, conv, NextMessageID(), "batch-1", "different"),
	}
	if _, err := messages.AppendBatch(ctx, conflictBatch, conv); !isIdempotentConflict(err) {
		t.Fatalf("AppendBatch(conflict) err = %v, want ErrIdempotentConflict", err)
	}

	// Empty batch is a no-op.
	if _, err := messages.AppendBatch(ctx, nil, conv); err != nil {
		t.Fatalf("AppendBatch(empty): %v", err)
	}
}

func testSeqContiguous(t *testing.T, store port.Store) {
	ctx := context.Background()
	conv := NewSingleConversation(t, "concurrent")
	messages := store.Messages()

	const goroutines = 48
	var wg sync.WaitGroup
	seqs := make([]domainmodel.Seq, goroutines)
	errs := make([]error, goroutines)
	start := make(chan struct{})
	for i := 0; i < goroutines; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			<-start
			message := NewTextMessage(t, conv, NextMessageID(), fmt.Sprintf("concurrent-%d", index), fmt.Sprintf("body-%d", index))
			result, err := messages.Append(ctx, message, conv)
			if err != nil {
				errs[index] = err
				return
			}
			seqs[index] = result.Message.Seq
		}(i)
	}
	close(start)
	wg.Wait()

	seen := make(map[domainmodel.Seq]bool, goroutines)
	for i, err := range errs {
		if err != nil {
			t.Fatalf("concurrent append %d: %v", i, err)
		}
		if seqs[i] <= 0 {
			t.Fatalf("concurrent append %d got seq %d", i, seqs[i])
		}
		if seen[seqs[i]] {
			t.Fatalf("duplicate seq %d under concurrency", seqs[i])
		}
		seen[seqs[i]] = true
	}
	for expected := domainmodel.Seq(1); expected <= goroutines; expected++ {
		if !seen[expected] {
			t.Fatalf("seq stream missing %d (got %v)", expected, seqs)
		}
	}
}

func testConversationProjections(t *testing.T, store port.Store) {
	ctx := context.Background()
	conv := NewSingleConversation(t, "convproj")
	messages := store.Messages()
	conversations := store.Conversations()

	baseline, err := conversations.Count(ctx)
	if err != nil {
		t.Fatalf("conversation Count(baseline): %v", err)
	}
	if _, err := conversations.ListRecent(ctx, 10); err != nil {
		t.Fatalf("conversation ListRecent(before): %v", err)
	}

	appended, err := messages.Append(ctx, NewTextMessage(t, conv, NextMessageID(), "convproj-1", "hello"), conv)
	if err != nil {
		t.Fatalf("Append: %v", err)
	}
	applyState(t, store, appended.Message)
	count, err := conversations.Count(ctx)
	if err != nil {
		t.Fatalf("conversation Count: %v", err)
	}
	if count-baseline != 1 {
		t.Fatalf("conversation count delta = %d, want 1 (baseline %d)", count-baseline, baseline)
	}
	recent, err := conversations.ListRecent(ctx, 100)
	if err != nil {
		t.Fatalf("ListRecent: %v", err)
	}
	found := false
	for _, item := range recent {
		if item.ConversationID != conv.ID {
			continue
		}
		found = true
		if item.MaxSeq != 1 || item.LastMessageID != appended.Message.ID {
			t.Fatalf("recent item = %+v, want max:1 last:%d", item, appended.Message.ID)
		}
	}
	if !found {
		t.Fatalf("ListRecent does not contain the test conversation %s", conv.ID)
	}
}

func testStateProjections(t *testing.T, store port.Store) {
	ctx := context.Background()
	conv := NewSingleConversation(t, "state")
	messages := store.Messages()
	states := store.States()

	first, err := messages.Append(ctx, NewTextMessage(t, conv, NextMessageID(), "state-1", "one"), conv)
	if err != nil {
		t.Fatalf("Append(1): %v", err)
	}
	applyState(t, store, first.Message)
	second, err := messages.Append(ctx, NewTextMessage(t, conv, NextMessageID(), "state-2", "two"), conv)
	if err != nil {
		t.Fatalf("Append(2): %v", err)
	}
	applyState(t, store, second.Message)

	// RepairDirect is idempotent on the already-materialised rows.
	if err := states.RepairDirect(ctx, conv.SingleUserA, conv.ID); err != nil {
		t.Fatalf("RepairDirect(sender): %v", err)
	}
	if err := states.RepairDirect(ctx, conv.SingleUserB, conv.ID); err != nil {
		t.Fatalf("RepairDirect(receiver): %v", err)
	}

	receiverState, err := states.QueryState(ctx, conv.SingleUserB, conv.ID)
	if err != nil {
		t.Fatalf("QueryState(receiver): %v", err)
	}
	if receiverState.MaxSeq != 2 || receiverState.UnreadCount != 2 || receiverState.HasReadSeq != 0 {
		t.Fatalf("receiver state = %+v, want max:2 unread:2 read:0", receiverState)
	}
	if receiverState.LastMessage == nil || receiverState.LastMessage.Seq != 2 {
		t.Fatalf("receiver last message = %+v, want seq 2", receiverState.LastMessage)
	}

	senderState, err := states.QueryState(ctx, conv.SingleUserA, conv.ID)
	if err != nil {
		t.Fatalf("QueryState(sender): %v", err)
	}
	if senderState.UnreadCount != 0 {
		t.Fatalf("sender unread = %d, want 0 (own messages never count)", senderState.UnreadCount)
	}

	batchStates, err := states.QueryStates(ctx, conv.SingleUserB, []domainmodel.ConversationID{conv.ID})
	if err != nil {
		t.Fatalf("QueryStates: %v", err)
	}
	if len(batchStates) != 1 || batchStates[0].UnreadCount != 2 || batchStates[0].MaxSeq != 2 {
		t.Fatalf("batch states = %+v", batchStates)
	}

	bounds, err := states.Bounds(ctx, conv.SingleUserB, conv.ID)
	if err != nil {
		t.Fatalf("Bounds: %v", err)
	}
	if bounds.MaxSeq != 2 || bounds.VisibleStartSeq != 0 {
		t.Fatalf("bounds = %+v", bounds)
	}

	// Mark-read is lock + advance + re-read inside one unit of work.
	updated := false
	err = store.WithinTransaction(ctx, func(ctx context.Context, repos port.Repositories) error {
		progress, err := repos.States.LockReadState(ctx, conv.SingleUserB, conv.ID)
		if err != nil {
			return err
		}
		target, advanced, err := progress.Advance(2)
		if err != nil {
			return err
		}
		updated = advanced
		if err := repos.States.AdvanceLastReadSeq(ctx, conv.SingleUserB, conv.ID, target); err != nil {
			return err
		}
		receiverState, err = repos.States.QueryState(ctx, conv.SingleUserB, conv.ID)
		return err
	})
	if err != nil {
		t.Fatalf("mark read transaction: %v", err)
	}
	if !updated || receiverState.HasReadSeq != 2 || receiverState.UnreadCount != 0 {
		t.Fatalf("after mark read: updated=%v read=%d unread=%d", updated, receiverState.HasReadSeq, receiverState.UnreadCount)
	}

	// The watermark never moves backwards.
	if err := states.AdvanceLastReadSeq(ctx, conv.SingleUserB, conv.ID, 1); err != nil {
		t.Fatalf("AdvanceLastReadSeq(backwards): %v", err)
	}
	after, err := states.QueryState(ctx, conv.SingleUserB, conv.ID)
	if err != nil {
		t.Fatalf("QueryState(after backwards): %v", err)
	}
	if after.HasReadSeq != 2 {
		t.Fatalf("read watermark = %d, want 2", after.HasReadSeq)
	}

	ids, err := states.ListConversationIDs(ctx, conv.SingleUserB)
	if err != nil {
		t.Fatalf("ListConversationIDs: %v", err)
	}
	if len(ids) != 1 || ids[0] != conv.ID {
		t.Fatalf("conversation ids = %v, want [%s]", ids, conv.ID)
	}

	if _, err := states.QueryState(ctx, conv.SingleUserB, mustConversationID(t, "single:ghost-a:ghost-b")); !domainerrors.IsNotFound(err) {
		t.Fatalf("QueryState(missing) err = %v, want not found", err)
	}
}

// testDeferredStateApplier exercises the pipeline StateApplier when the backend
// implements it (memory/redis/discard). Postgres uses stateapply instead and is
// covered by its own integration test, so it is skipped here.
func testDeferredStateApplier(t *testing.T, store port.Store) {
	applier, ok := store.(pipeline.StateApplier)
	if !ok {
		t.Skip("backend does not implement pipeline.StateApplier (Postgres uses stateapply)")
	}
	ctx := context.Background()
	groupID := fmt.Sprintf("ct-contract-group-%d", NextMessageID())
	conv, err := domainmodel.NewConversation(domainmodel.ChatTypeGroup, "", "", groupID)
	if err != nil {
		t.Fatalf("NewConversation(group): %v", err)
	}
	sender := fmt.Sprintf("ct-contract-group-sender-%d", NextMessageID())
	member := fmt.Sprintf("ct-contract-group-member-%d", NextMessageID())
	message := newGroupMessage(t, conv, NextMessageID(), "group-1", "hello group", sender, groupID, []string{sender, member})
	appended, err := store.Messages().Append(ctx, message, conv)
	if err != nil {
		t.Fatalf("Append(group): %v", err)
	}

	err = applier.ApplyBatch(ctx, []pipeline.StateEvent{{
		ConversationID: conv.ID.String(),
		ChatType:       domainmodel.ChatTypeGroup.String(),
		SenderID:       sender,
		VisibleUserIDs: []string{sender, member},
		Seq:            appended.Message.Seq.Int64(),
		ServerMsgID:    appended.Message.ID.String(),
		SendTime:       time.Now().UTC(),
	}})
	if err != nil {
		t.Fatalf("ApplyBatch: %v", err)
	}

	memberState, err := store.States().QueryState(ctx, member, conv.ID)
	if err != nil {
		t.Fatalf("QueryState(member): %v", err)
	}
	if memberState.MaxSeq != 1 || memberState.UnreadCount != 1 {
		t.Fatalf("member state = %+v, want max:1 unread:1", memberState)
	}
	// A group member's visible_start_seq is seq-1, so the first message is visible.
	if memberState.HasReadSeq != 0 {
		t.Fatalf("member read = %d, want 0", memberState.HasReadSeq)
	}
	senderState, err := store.States().QueryState(ctx, sender, conv.ID)
	if err != nil {
		t.Fatalf("QueryState(sender): %v", err)
	}
	if senderState.UnreadCount != 0 {
		t.Fatalf("group sender unread = %d, want 0", senderState.UnreadCount)
	}

	// Replaying the event is idempotent.
	if err := applier.ApplyBatch(ctx, []pipeline.StateEvent{{
		ConversationID: conv.ID.String(),
		ChatType:       domainmodel.ChatTypeGroup.String(),
		SenderID:       sender,
		VisibleUserIDs: []string{sender, member},
		Seq:            appended.Message.Seq.Int64(),
		ServerMsgID:    appended.Message.ID.String(),
		SendTime:       time.Now().UTC(),
	}}); err != nil {
		t.Fatalf("ApplyBatch(replay): %v", err)
	}
	replayed, err := store.States().QueryState(ctx, member, conv.ID)
	if err != nil {
		t.Fatalf("QueryState(member after replay): %v", err)
	}
	if replayed.UnreadCount != 1 || replayed.HasReadSeq != 0 {
		t.Fatalf("replayed member state = %+v", replayed)
	}
}

// stateApplier is the optional deferred-state seam. Postgres wraps its
// stateapply.Applier so the contract can materialise the same projections the
// running service produces; memory/redis/discard implement it directly.
type stateApplier interface {
	ApplyBatch(ctx context.Context, events []pipeline.StateEvent) error
}

// applyState projects one committed message's derived state when the backend
// exposes the seam (all of them do in the production wiring; Postgres only via
// its pipeline applier, which the integration test wraps).
func applyState(t *testing.T, store port.Store, message *domainmodel.Message) {
	t.Helper()
	applier, ok := store.(stateApplier)
	if !ok || message == nil {
		return
	}
	event := pipeline.StateEvent{
		ConversationID: message.ConversationID.String(),
		ChatType:       message.ChatType.String(),
		SenderID:       message.SenderID,
		VisibleUserIDs: message.VisibleUserIDs(),
		Seq:            message.Seq.Int64(),
		ServerMsgID:    message.ID.String(),
		SendTime:       message.ClientSendTime,
	}
	if event.SendTime.IsZero() {
		event.SendTime = time.Now().UTC()
	}
	if err := applier.ApplyBatch(context.Background(), []pipeline.StateEvent{event}); err != nil {
		t.Fatalf("ApplyBatch: %v", err)
	}
}

// --- helpers -----------------------------------------------------------------

var idCounter int64

// NextMessageID returns a process-unique positive snowflake-like message id.
func NextMessageID() domainmodel.MessageID {
	return domainmodel.MessageID(time.Now().UnixNano() + atomic.AddInt64(&idCounter, 1))
}

// NewSingleConversation builds an isolated single-chat conversation for a test.
func NewSingleConversation(t *testing.T, tag string) domainmodel.Conversation {
	t.Helper()
	suffix := NextMessageID().Int64()
	userA := fmt.Sprintf("ct-%s-a-%d", tag, suffix)
	userB := fmt.Sprintf("ct-%s-b-%d", tag, suffix)
	conv, err := domainmodel.NewConversation(domainmodel.ChatTypeSingle, userA, userB, "")
	if err != nil {
		t.Fatalf("NewConversation: %v", err)
	}
	return conv
}

// NewTextMessage builds a validated single-chat text message for a test.
func NewTextMessage(t *testing.T, conv domainmodel.Conversation, id domainmodel.MessageID, clientMsgID, text string) *domainmodel.Message {
	t.Helper()
	content, err := domainmodel.NewContent("text", text)
	if err != nil {
		t.Fatalf("NewContent: %v", err)
	}
	message, err := domainmodel.NewMessage(domainmodel.NewMessageParams{
		ID:             id,
		ClientMsgID:    clientMsgID,
		SenderID:       conv.SingleUserA,
		ReceiverID:     conv.SingleUserB,
		ChatType:       domainmodel.ChatTypeSingle,
		ConversationID: conv.ID,
		Content:        content,
		Origin:         domainmodel.MessageOriginHuman,
		ClientSendTime: time.Now().UTC(),
	})
	if err != nil {
		t.Fatalf("NewMessage: %v", err)
	}
	return message
}

func newGroupMessage(t *testing.T, conv domainmodel.Conversation, id domainmodel.MessageID, clientMsgID, text, sender, groupID string, participants []string) *domainmodel.Message {
	t.Helper()
	content, err := domainmodel.NewContent("text", text)
	if err != nil {
		t.Fatalf("NewContent: %v", err)
	}
	message, err := domainmodel.NewMessage(domainmodel.NewMessageParams{
		ID:             id,
		ClientMsgID:    clientMsgID,
		SenderID:       sender,
		GroupID:        groupID,
		ChatType:       domainmodel.ChatTypeGroup,
		ConversationID: conv.ID,
		Content:        content,
		Origin:         domainmodel.MessageOriginHuman,
		ClientSendTime: time.Now().UTC(),
		Participants:   participants,
	})
	if err != nil {
		t.Fatalf("NewMessage(group): %v", err)
	}
	return message
}

func mustConversationID(t *testing.T, raw string) domainmodel.ConversationID {
	t.Helper()
	conversationID, err := domainmodel.ParseConversationID(raw)
	if err != nil {
		t.Fatalf("ParseConversationID(%q): %v", raw, err)
	}
	return conversationID
}

func isIdempotentConflict(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, domainerrors.ErrIdempotentConflict) {
		return true
	}
	return domainerrors.CodeOf(err) == domainerrors.CodeAlreadyExists
}

package discard_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	domainerrors "github.com/wujunhui99/agents_im/service/messages/internal/domain/errors"
	domainmodel "github.com/wujunhui99/agents_im/service/messages/internal/domain/model"
	"github.com/wujunhui99/agents_im/service/messages/internal/infrastructure/persistence/discard"
	"github.com/wujunhui99/agents_im/service/messages/internal/infrastructure/persistence/storetest"
	"github.com/wujunhui99/agents_im/service/messages/internal/pipeline"
)

func TestDiscardAppendSeqAndIdempotency(t *testing.T) {
	ctx := context.Background()
	store := discard.NewStore(discard.Config{})
	conversation := storetest.NewSingleConversation(t, "discard")
	messages := store.Messages()

	first := storetest.NewTextMessage(t, conversation, storetest.NextMessageID(), "discard-1", "hello")
	appended, err := messages.Append(ctx, first, conversation)
	if err != nil {
		t.Fatalf("Append(first): %v", err)
	}
	if appended.Deduplicated || appended.Message.Seq != 1 {
		t.Fatalf("first = dedup:%v seq:%d, want dedup:false seq:1", appended.Deduplicated, appended.Message.Seq)
	}
	if appended.Message.ServerReceivedAt.IsZero() || appended.Message.PublicID == "" {
		t.Fatalf("synthetic message must carry server_received_at and public_id: %+v", appended.Message)
	}
	// The ACK still carries the request body (discard only skips persistence).
	if got := appended.Message.Content.ClientValue(); got != "hello" {
		t.Fatalf("ACK content = %q, want hello", got)
	}

	replay := storetest.NewTextMessage(t, conversation, storetest.NextMessageID(), "discard-1", "hello")
	replayed, err := messages.Append(ctx, replay, conversation)
	if err != nil {
		t.Fatalf("Append(replay): %v", err)
	}
	if !replayed.Deduplicated || replayed.Message.Seq != 1 || replayed.Message.ID != appended.Message.ID {
		t.Fatalf("replay = dedup:%v seq:%d id:%d, want dedup:true seq:1 id:%d",
			replayed.Deduplicated, replayed.Message.Seq, replayed.Message.ID, appended.Message.ID)
	}

	conflict := storetest.NewTextMessage(t, conversation, storetest.NextMessageID(), "discard-1", "different")
	if _, err := messages.Append(ctx, conflict, conversation); !errors.Is(err, domainerrors.ErrIdempotentConflict) {
		t.Fatalf("conflicting replay err = %v, want ErrIdempotentConflict", err)
	}

	second := storetest.NewTextMessage(t, conversation, storetest.NextMessageID(), "discard-2", "world")
	appendedSecond, err := messages.Append(ctx, second, conversation)
	if err != nil {
		t.Fatalf("Append(second): %v", err)
	}
	if appendedSecond.Message.Seq != 2 {
		t.Fatalf("second seq = %d, want 2", appendedSecond.Message.Seq)
	}

	// No message rows are kept: reads are intentionally empty.
	count, err := messages.Count(ctx)
	if err != nil || count != 0 {
		t.Fatalf("Count = %d (err %v), want 0", count, err)
	}
	page, err := messages.ListRange(ctx, conversation.ID, 1, 0, 2, 10, domainmodel.OrderAsc)
	if err != nil {
		t.Fatalf("ListRange: %v", err)
	}
	if len(page.Messages) != 0 || !page.IsEnd {
		t.Fatalf("ListRange = %+v, want empty end page", page)
	}

	// FindBySenderClient keeps the metadata of the committed key (no body).
	found, err := messages.FindBySenderClient(ctx, first.SenderID, "discard-1")
	if err != nil {
		t.Fatalf("FindBySenderClient: %v", err)
	}
	if found.ID != appended.Message.ID || found.Seq != 1 {
		t.Fatalf("found = id:%d seq:%d, want id:%d seq:1", found.ID, found.Seq, appended.Message.ID)
	}
	if _, err := messages.FindBySenderClient(ctx, first.SenderID, "missing"); !domainerrors.IsNotFound(err) {
		t.Fatalf("FindBySenderClient(missing) err = %v, want not found", err)
	}

	// Conversation counters keep the seq watermarks.
	conversationCount, err := store.Conversations().Count(ctx)
	if err != nil || conversationCount != 1 {
		t.Fatalf("conversation count = %d (err %v), want 1", conversationCount, err)
	}
	recent, err := store.Conversations().ListRecent(ctx, 10)
	if err != nil {
		t.Fatalf("ListRecent: %v", err)
	}
	if len(recent) != 1 || recent[0].MaxSeq != 2 || recent[0].LastMessageID != appendedSecond.Message.ID {
		t.Fatalf("recent = %+v", recent)
	}

	if err := store.Ping(ctx); err != nil {
		t.Fatalf("Ping: %v", err)
	}
	if _, err := store.Cleanup(ctx); err != nil {
		t.Fatalf("Cleanup: %v", err)
	}
}

func TestDiscardConcurrentSeqUnique(t *testing.T) {
	ctx := context.Background()
	store := discard.NewStore(discard.Config{})
	conversation := storetest.NewSingleConversation(t, "discard-concurrent")
	messages := store.Messages()

	const goroutines = 64
	var wg sync.WaitGroup
	seqs := make([]int64, goroutines)
	errs := make([]error, goroutines)
	start := make(chan struct{})
	for i := 0; i < goroutines; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			<-start
			message := storetest.NewTextMessage(t, conversation, storetest.NextMessageID(), fmt.Sprintf("discard-concurrent-%d", index), "body")
			result, err := messages.Append(ctx, message, conversation)
			if err != nil {
				errs[index] = err
				return
			}
			seqs[index] = result.Message.Seq.Int64()
		}(i)
	}
	close(start)
	wg.Wait()

	seen := make(map[int64]bool, goroutines)
	for i, err := range errs {
		if err != nil {
			t.Fatalf("concurrent append %d: %v", i, err)
		}
		if seen[seqs[i]] {
			t.Fatalf("duplicate seq %d", seqs[i])
		}
		seen[seqs[i]] = true
	}
	for expected := int64(1); expected <= goroutines; expected++ {
		if !seen[expected] {
			t.Fatalf("seq %d missing (got %v)", expected, seqs)
		}
	}
}

func TestDiscardIdempotencyCacheIsBounded(t *testing.T) {
	ctx := context.Background()
	store := discard.NewStore(discard.Config{IdempotencyEntries: 2, IdempotencyTTL: time.Minute})
	conversation := storetest.NewSingleConversation(t, "discard-lru")

	for i := 0; i < 3; i++ {
		message := storetest.NewTextMessage(t, conversation, storetest.NextMessageID(), fmt.Sprintf("lru-%d", i), "body")
		if _, err := store.Messages().Append(ctx, message, conversation); err != nil {
			t.Fatalf("Append(%d): %v", i, err)
		}
	}
	// lru-0 has been evicted, so a replay is treated as a brand new message.
	replay := storetest.NewTextMessage(t, conversation, storetest.NextMessageID(), "lru-0", "body")
	result, err := store.Messages().Append(ctx, replay, conversation)
	if err != nil {
		t.Fatalf("Append(evicted replay): %v", err)
	}
	if result.Deduplicated {
		t.Fatal("an evicted idempotency key must not deduplicate")
	}
	if result.Message.Seq != 4 {
		t.Fatalf("evicted replay seq = %d, want 4", result.Message.Seq)
	}
}

func TestDiscardIdempotencyTTL(t *testing.T) {
	ctx := context.Background()
	store := discard.NewStore(discard.Config{IdempotencyTTL: 10 * time.Millisecond})
	conversation := storetest.NewSingleConversation(t, "discard-ttl")

	first := storetest.NewTextMessage(t, conversation, storetest.NextMessageID(), "ttl-1", "body")
	if _, err := store.Messages().Append(ctx, first, conversation); err != nil {
		t.Fatalf("Append: %v", err)
	}
	time.Sleep(30 * time.Millisecond)
	replay := storetest.NewTextMessage(t, conversation, storetest.NextMessageID(), "ttl-1", "body")
	result, err := store.Messages().Append(ctx, replay, conversation)
	if err != nil {
		t.Fatalf("Append(expired replay): %v", err)
	}
	if result.Deduplicated {
		t.Fatal("an expired idempotency key must not deduplicate")
	}
}

// TestDiscardAppliesStateRows checks the deferred state applier path: the
// discard backend still answers mark-read/bounds from in-memory counters.
func TestDiscardAppliesStateRows(t *testing.T) {
	ctx := context.Background()
	store := discard.NewStore(discard.Config{})
	conversation := storetest.NewSingleConversation(t, "discard-state")
	message := storetest.NewTextMessage(t, conversation, storetest.NextMessageID(), "state-1", "hello")
	appended, err := store.Messages().Append(ctx, message, conversation)
	if err != nil {
		t.Fatalf("Append: %v", err)
	}
	if err := store.States().RepairDirect(ctx, conversation.SingleUserA, conversation.ID); err != nil {
		t.Fatalf("RepairDirect: %v", err)
	}
	if err := store.States().RepairDirect(ctx, conversation.SingleUserB, conversation.ID); err != nil {
		t.Fatalf("RepairDirect(receiver): %v", err)
	}
	state, err := store.States().QueryState(ctx, conversation.SingleUserB, conversation.ID)
	if err != nil {
		t.Fatalf("QueryState: %v", err)
	}
	if state.MaxSeq != appended.Message.Seq || state.UnreadCount != 1 {
		t.Fatalf("state = %+v, want max:%d unread:1", state, appended.Message.Seq)
	}
	var applier pipeline.StateApplier = store
	if err := applier.ApplyBatch(ctx, nil); err != nil {
		t.Fatalf("ApplyBatch(empty): %v", err)
	}
}

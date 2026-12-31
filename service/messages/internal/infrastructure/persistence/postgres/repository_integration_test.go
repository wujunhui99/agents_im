//go:build integration

package postgres_test

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	zeropostgres "github.com/zeromicro/go-zero/core/stores/postgres"

	"github.com/wujunhui99/agents_im/service/messages/internal/application/port"
	domainerrors "github.com/wujunhui99/agents_im/service/messages/internal/domain/errors"
	domainmodel "github.com/wujunhui99/agents_im/service/messages/internal/domain/model"
	"github.com/wujunhui99/agents_im/service/messages/internal/domain/service"
	msgpostgres "github.com/wujunhui99/agents_im/service/messages/internal/infrastructure/persistence/postgres"
	msgmodel "github.com/wujunhui99/agents_im/service/messages/internal/model"
	"github.com/wujunhui99/agents_im/service/messages/internal/writebatch"
)

// TestMessageRepositoryAppendReadAndState covers the Postgres adapter against a
// real database: seq allocation, idempotent replay/conflict, range paging and
// the mark-read transaction. It needs db/migrations applied:
//
//	DATABASE_URL=postgres://agents_im:agents_im@127.0.0.1:55432/agents_im \
//	  go test -tags integration ./service/messages/internal/infrastructure/persistence/postgres/ -count=1
func TestMessageRepositoryAppendReadAndState(t *testing.T) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dsn = os.Getenv("AGENTS_IM_POSTGRES_DSN")
	}
	if dsn == "" {
		t.Skip("DATABASE_URL or AGENTS_IM_POSTGRES_DSN is required for messages integration tests")
	}

	conn := zeropostgres.New(dsn)
	messages := msgmodel.NewMessagesModel(conn)
	threads := msgmodel.NewConversationThreadsModel(conn)
	states := msgmodel.NewUserConversationStatesModel(conn)
	batcher, err := writebatch.New(messages, threads, writebatch.Config{MaxBatch: 8})
	if err != nil {
		t.Fatalf("build write batcher: %v", err)
	}
	store := msgpostgres.NewStore(messages, threads, states, batcher)

	ctx := context.Background()
	uniq := time.Now().UnixNano()
	sender := fmt.Sprintf("ddd-sender-%d", uniq)
	receiver := fmt.Sprintf("ddd-receiver-%d", uniq)
	conversation, err := domainmodel.NewConversation(domainmodel.ChatTypeSingle, sender, receiver, "")
	if err != nil {
		t.Fatalf("NewConversation: %v", err)
	}
	t.Cleanup(func() {
		_, _ = conn.ExecCtx(context.Background(), `delete from messages where conversation_id = $1`, conversation.ID.String())
		_, _ = conn.ExecCtx(context.Background(), `delete from user_conversation_states where conversation_id = $1`, conversation.ID.String())
		_, _ = conn.ExecCtx(context.Background(), `delete from conversation_threads where conversation_id = $1`, conversation.ID.String())
	})

	first := newDomainMessage(t, conversation, uniq, fmt.Sprintf("ddd-cmid-1-%d", uniq), "hello")
	appended, err := store.Messages().Append(ctx, first, conversation)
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

	// Idempotent replay of the same payload returns the original row.
	replay, err := store.Messages().Append(ctx, newDomainMessage(t, conversation, uniq, fmt.Sprintf("ddd-cmid-1-%d", uniq), "hello"), conversation)
	if err != nil {
		t.Fatalf("Append(replay): %v", err)
	}
	if !replay.Deduplicated || replay.Message.Seq != 1 {
		t.Fatalf("replay = dedup:%v seq:%d, want dedup:true seq:1", replay.Deduplicated, replay.Message.Seq)
	}

	// Same idempotency key with a different payload is a conflict.
	conflict := newDomainMessage(t, conversation, uniq, fmt.Sprintf("ddd-cmid-1-%d", uniq), "different")
	if _, err := store.Messages().Append(ctx, conflict, conversation); !errorsIsIdempotentConflict(err) {
		t.Fatalf("conflicting replay err = %v, want ErrIdempotentConflict", err)
	}

	// The seq stream stays contiguous.
	second := newDomainMessage(t, conversation, uniq+1, fmt.Sprintf("ddd-cmid-2-%d", uniq), "world")
	appended, err = store.Messages().Append(ctx, second, conversation)
	if err != nil {
		t.Fatalf("Append(second): %v", err)
	}
	if appended.Message.Seq != 2 {
		t.Fatalf("second seq = %d, want 2", appended.Message.Seq)
	}

	page, err := store.Messages().ListRange(ctx, conversation.ID, 1, 2, 2, 10, domainmodel.OrderAsc)
	if err != nil {
		t.Fatalf("ListRange: %v", err)
	}
	if len(page.Messages) != 2 || page.Messages[0].Seq != 1 || page.Messages[1].Seq != 2 {
		t.Fatalf("page = %+v", page)
	}
	if page.Messages[0].Content.ClientValue() != "hello" {
		t.Fatalf("content = %q, want hello", page.Messages[0].Content.ClientValue())
	}

	// The read path's state view sees both written seqs.
	if err := store.States().RepairDirect(ctx, sender, conversation.ID); err != nil {
		t.Fatalf("RepairDirect(sender): %v", err)
	}
	if err := store.States().RepairDirect(ctx, receiver, conversation.ID); err != nil {
		t.Fatalf("RepairDirect(receiver): %v", err)
	}
	state, err := store.States().QueryState(ctx, receiver, conversation.ID)
	if err != nil {
		t.Fatalf("QueryState: %v", err)
	}
	if state.MaxSeq != 2 || state.UnreadCount != 2 {
		t.Fatalf("state max/unread = %d/%d, want 2/2", state.MaxSeq, state.UnreadCount)
	}

	// N1: the sender's own messages never count as the sender's unread, and the
	// batch read returns the same projection as the single-conversation read.
	senderState, err := store.States().QueryState(ctx, sender, conversation.ID)
	if err != nil {
		t.Fatalf("QueryState(sender): %v", err)
	}
	if senderState.MaxSeq != 2 || senderState.UnreadCount != 0 {
		t.Fatalf("sender state max/unread = %d/%d, want 2/0", senderState.MaxSeq, senderState.UnreadCount)
	}
	batchStates, err := store.States().QueryStates(ctx, receiver, []domainmodel.ConversationID{conversation.ID})
	if err != nil {
		t.Fatalf("QueryStates(receiver): %v", err)
	}
	if len(batchStates) != 1 || batchStates[0].UnreadCount != state.UnreadCount || batchStates[0].MaxSeq != state.MaxSeq {
		t.Fatalf("batch state = %+v, want single state %+v", batchStates, state)
	}

	// Mark-read runs in the unit of work's transaction: lock, advance, re-read.
	updated := false
	err = store.WithinTransaction(ctx, func(ctx context.Context, repos port.Repositories) error {
		progress, err := repos.States.LockReadState(ctx, receiver, conversation.ID)
		if err != nil {
			return err
		}
		target, advanced, err := progress.Advance(2)
		if err != nil {
			return err
		}
		updated = advanced
		if err := repos.States.AdvanceLastReadSeq(ctx, receiver, conversation.ID, target); err != nil {
			return err
		}
		state, err = repos.States.QueryState(ctx, receiver, conversation.ID)
		return err
	})
	if err != nil {
		t.Fatalf("mark read transaction: %v", err)
	}
	if !updated || state.HasReadSeq != 2 || state.UnreadCount != 0 {
		t.Fatalf("after mark read: updated=%v read=%d unread=%d", updated, state.HasReadSeq, state.UnreadCount)
	}

	// An explicit seq allocator hands out the following block.
	allocated, err := store.SeqAllocator().Allocate(ctx, conversation, 3)
	if err != nil {
		t.Fatalf("Allocate: %v", err)
	}
	if allocated.Count() != 3 || allocated.First() != 3 || allocated.Last() != 5 {
		t.Fatalf("allocated range = [%d,%d] count %d, want [3,5]", allocated.First(), allocated.Last(), allocated.Count())
	}
	var _ service.SeqAllocator = store.SeqAllocator()

	// FindBySenderClient resolves the idempotency key.
	found, err := store.Messages().FindBySenderClient(ctx, sender, fmt.Sprintf("ddd-cmid-1-%d", uniq))
	if err != nil {
		t.Fatalf("FindBySenderClient: %v", err)
	}
	if found.Seq != 1 {
		t.Fatalf("found seq = %d, want 1", found.Seq)
	}
}

func newDomainMessage(t *testing.T, conversation domainmodel.Conversation, uniq int64, clientMsgID, text string) *domainmodel.Message {
	t.Helper()
	content, err := domainmodel.NewContent("text", text)
	if err != nil {
		t.Fatalf("NewContent: %v", err)
	}
	message, err := domainmodel.NewMessage(domainmodel.NewMessageParams{
		ID:             domainmodel.MessageID(uniq),
		ClientMsgID:    clientMsgID,
		SenderID:       conversation.SingleUserA,
		ReceiverID:     conversation.SingleUserB,
		ChatType:       domainmodel.ChatTypeSingle,
		ConversationID: conversation.ID,
		Content:        content,
		Origin:         domainmodel.MessageOriginHuman,
		ClientSendTime: time.Now().UTC(),
		Participants:   []string{conversation.SingleUserA, conversation.SingleUserB},
	})
	if err != nil {
		t.Fatalf("NewMessage: %v", err)
	}
	return message
}

func errorsIsIdempotentConflict(err error) bool {
	return err != nil && (err == domainerrors.ErrIdempotentConflict || domainerrors.CodeOf(err) == domainerrors.CodeAlreadyExists)
}

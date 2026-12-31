package svc

import (
	"context"
	"testing"
	"time"

	"github.com/wujunhui99/agents_im/service/messages/internal/application/command"
	"github.com/wujunhui99/agents_im/service/messages/internal/config"
	"github.com/wujunhui99/agents_im/service/messages/internal/infrastructure/persistence/memory"
	"github.com/wujunhui99/agents_im/service/messages/internal/pipeline"
)

type noopPusher struct{}

func (noopPusher) PushBatch(context.Context, []pipeline.Event) error { return nil }

// TestAppUsesSelectedStorageBackend proves the composition root's backend switch
// end to end: with Storage=memory the assembled Application writes messages,
// projects state and answers MarkRead without any Postgres model being wired
// (ServiceContext.Messages/Threads/States stay nil).
func TestAppUsesSelectedStorageBackend(t *testing.T) {
	ctx := context.Background()
	store := memory.NewStore()
	pipe, err := pipeline.New(pipeline.Config{Buffer: 256, Workers: 1, EnqueueTimeout: time.Second}, noopPusher{}, store)
	if err != nil {
		t.Fatalf("pipeline.New: %v", err)
	}
	pipe.Start()
	t.Cleanup(func() { _ = pipe.Shutdown() })

	ids, err := newMsgIDGenerator(config.SnowflakeConfig{})
	if err != nil {
		t.Fatalf("newMsgIDGenerator: %v", err)
	}
	svcCtx := &ServiceContext{
		Storage:        store,
		StorageBackend: string(backendMemory),
		Pipeline:       pipe,
		StateApplier:   store,
		MsgIDGen:       ids,
	}
	app := svcCtx.App()
	if app == nil || app.SendMessage == nil || app.MarkRead == nil {
		t.Fatal("App must assemble the send/mark-read handlers")
	}

	result, err := app.SendMessage.Handle(ctx, command.SendMessage{
		SenderID:    "usr_alice",
		ReceiverID:  "usr_bob",
		ChatType:    "single",
		ClientMsgID: "backend-switch-1",
		ContentType: "text",
		Content:     "hello memory",
	})
	if err != nil {
		t.Fatalf("SendMessage: %v", err)
	}
	if result.Deduplicated || result.Message.Seq != 1 {
		t.Fatalf("send result = dedup:%v seq:%d, want dedup:false seq:1", result.Deduplicated, result.Message.Seq)
	}

	// The selected backend is the one the write path used.
	count, err := store.Messages().Count(ctx)
	if err != nil || count != 1 {
		t.Fatalf("memory count = %d (err %v), want 1", count, err)
	}
	page, err := store.Messages().ListRange(ctx, result.Message.ConversationID, 1, 0, 1, 10, "asc")
	if err != nil {
		t.Fatalf("ListRange: %v", err)
	}
	if len(page.Messages) != 1 || page.Messages[0].Content.ClientValue() != "hello memory" {
		t.Fatalf("stored page = %+v", page)
	}

	// The state lane materialises the receiver's row asynchronously.
	deadline := time.Now().Add(2 * time.Second)
	for {
		state, stateErr := store.States().QueryState(ctx, "usr_bob", result.Message.ConversationID)
		if stateErr == nil && state.UnreadCount == 1 && state.MaxSeq == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("receiver state never materialised: state=%+v err=%v", state, stateErr)
		}
		time.Sleep(10 * time.Millisecond)
	}

	// MarkRead is the unit-of-work path on the same backend.
	marked, err := app.MarkRead.Handle(ctx, command.MarkRead{
		UserID:         "usr_bob",
		ConversationID: result.Message.ConversationID.String(),
		HasReadSeq:     1,
	})
	if err != nil {
		t.Fatalf("MarkRead: %v", err)
	}
	if !marked.Updated || marked.State.HasReadSeq != 1 || marked.State.UnreadCount != 0 {
		t.Fatalf("mark read = %+v", marked)
	}
}

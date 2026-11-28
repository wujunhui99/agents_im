// Package stateapply applies the messages write path's deferred state rows
// (issue #704 P1).
//
// Before #704 a SendMessage transaction wrote five things: the conversation row
// lock + seq allocation, the message row, user_conversation_states rows for every
// visible member, the sender's read pointer, and the conversation's last-message
// projection. Only the first two are needed to answer the send: the rest are
// derived state that can be written milliseconds later.
//
// This package is the "later" side. The pipeline state lane hands it batches of
// event; it applies each batch in ONE transaction so a burst of sends costs one
// commit instead of five statements per message.
//
// Idempotency (required: a failed batch is retried from the start, and the read
// path may also replay an event after an idempotent send retry):
//   - UpsertVisible inserts the row or, on conflict, only bumps updated_at, so
//     re-running it never rewinds last_read_seq / visible_start_seq;
//   - UpsertSenderRead uses greatest(...), so it only ever advances;
//   - UpdateAfterMessage is guarded by max_seq = seq, so a replayed or out-of-order
//     event cannot move the conversation preview back to an older message.
package stateapply

import (
	"context"

	"github.com/wujunhui99/agents_im/service/msg/rpc/internal/model"
	"github.com/wujunhui99/agents_im/service/msg/rpc/internal/pipeline"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

// Applier writes deferred state rows through the same goctl models the write path
// uses. It is safe for concurrent use.
type Applier struct {
	messages model.MessagesModel
	threads  model.ConversationThreadsModel
	states   model.UserConversationStatesModel
}

// New builds an Applier. The messages model only provides the transaction entry
// point (all three models share one sqlx connection).
func New(messages model.MessagesModel, threads model.ConversationThreadsModel, states model.UserConversationStatesModel) *Applier {
	return &Applier{messages: messages, threads: threads, states: states}
}

// ApplyBatch applies every event in ONE transaction. The events may span
// conversations. A non-nil error means nothing in the batch was committed, so the
// caller's retry cannot double-apply anything.
func (a *Applier) ApplyBatch(ctx context.Context, events []pipeline.StateEvent) error {
	if len(events) == 0 {
		return nil
	}
	return a.messages.Transact(ctx, func(ctx context.Context, session sqlx.Session) error {
		threads := a.threads.WithSession(session)
		states := a.states.WithSession(session)
		for _, event := range events {
			// Group conversations seed visible_start_seq from the seq allocated
			// BEFORE this message (a member added later must not see backlog);
			// single conversations always start at 0, exactly as before #704.
			visibleStartSeq := int64(0)
			if event.ChatType == model.ChatTypeGroup {
				visibleStartSeq = event.Seq - 1
			}
			if len(event.VisibleUserIDs) > 0 {
				if err := states.UpsertVisible(ctx, event.VisibleUserIDs, event.ConversationID, visibleStartSeq); err != nil {
					return err
				}
			}
			if err := states.UpsertSenderRead(ctx, event.SenderID, event.ConversationID, event.Seq); err != nil {
				return err
			}
			if err := threads.UpdateAfterMessage(ctx, event.ConversationID, event.ServerMsgID, event.Seq, event.SendTime); err != nil {
				return err
			}
		}
		return nil
	})
}

// ApplyOne applies a single event. It is the synchronous fallback the write path
// uses when the state lane cannot accept the event (queue full / shutting down),
// so correctness never depends on the pipeline being healthy.
func (a *Applier) ApplyOne(ctx context.Context, event pipeline.StateEvent) error {
	return a.ApplyBatch(ctx, []pipeline.StateEvent{event})
}

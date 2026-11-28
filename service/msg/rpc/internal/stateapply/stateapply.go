// Package stateapply applies the messages write path's deferred state rows
// (issue #704 P1, coalescing added in issue #704 perf round2).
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
// Round2 additionally folds the two per-message state upserts (visible marker,
// sender read pointer) into ONE row per (account_id, conversation_id): a batch
// with N events of the same conversation now writes each participant at most once
// instead of N+1 statements per event. The fold preserves the pre-round2 end
// state, not just the latest event:
//
//   - visible_start_seq is seeded from the FIRST event of the batch that touches
//     the user, exactly like the old "insert once, later upserts only bump
//     updated_at" behaviour. Using the latest event would move a new row's
//     visibility boundary forward and hide messages of the same batch.
//   - last_read_seq takes the greatest seq seen for the user as sender.
//     ReadAdvanceSeq (0 for a non-sender) is what the SQL uses to decide whether
//     an ON CONFLICT should advance the existing read pointer.
//
// Idempotency (required: a failed batch is retried from the start, and the read
// path may also replay an event after an idempotent send retry):
//   - the merged upsert only seeds last_read_seq / visible_start_seq on insert and
//     uses greatest(...) for a sender's read advance, so re-running it never
//     rewinds last_read_seq / visible_start_seq;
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
	rows := coalesceStateRows(events)
	return a.messages.Transact(ctx, func(ctx context.Context, session sqlx.Session) error {
		threads := a.threads.WithSession(session)
		states := a.states.WithSession(session)
		// One statement for every (user, conversation) of the batch: both the
		// visible marker and the read pointer travel in the same VALUES row.
		if err := states.UpsertStates(ctx, rows); err != nil {
			return err
		}
		for _, event := range events {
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

// stateKey identifies one state row. Conversation comes first because one batch
// usually spans a handful of conversations but many users.
type stateKey struct {
	conversationID string
	userID         string
}

// stateAggregate accumulates one (user, conversation)'s contributions inside a
// batch before they are folded into a single StateUpsert.
type stateAggregate struct {
	key             stateKey
	visibleStartSeq int64 // seed for INSERT; from the first event touching the user
	latestSenderSeq int64 // greatest seq where this user is the sender
}

// coalesceStateRows folds the batch into at most one row per (user, conversation).
// The slice order follows first appearance so the generated SQL is deterministic.
func coalesceStateRows(events []pipeline.StateEvent) []model.StateUpsert {
	aggregates := make(map[stateKey]*stateAggregate, len(events))
	order := make([]*stateAggregate, 0, len(events))

	ensure := func(conversationID, userID string, visibleStartSeq int64) *stateAggregate {
		key := stateKey{conversationID: conversationID, userID: userID}
		if aggregate, ok := aggregates[key]; ok {
			return aggregate
		}
		aggregate := &stateAggregate{
			key:             key,
			visibleStartSeq: visibleStartSeq,
		}
		aggregates[key] = aggregate
		order = append(order, aggregate)
		return aggregate
	}

	for _, event := range events {
		// Group conversations seed visible_start_seq from the seq allocated
		// BEFORE this message (a member added later must not see backlog);
		// single conversations always start at 0, exactly as before #704.
		visibleStartSeq := int64(0)
		if event.ChatType == model.ChatTypeGroup {
			visibleStartSeq = event.Seq - 1
		}
		for _, userID := range event.VisibleUserIDs {
			// First appearance wins: later events must not move the insert seed
			// (the old code inserted once and never rewrote visible_start_seq).
			ensure(event.ConversationID, userID, visibleStartSeq)
		}
		// The sender is always part of VisibleUserIDs in the write path, but keep
		// the sender-only path explicit: it inserts visible_start_seq = 0, the
		// same as the old UpsertSenderRead.
		sender := ensure(event.ConversationID, event.SenderID, 0)
		if event.Seq > sender.latestSenderSeq {
			sender.latestSenderSeq = event.Seq
		}
	}

	rows := make([]model.StateUpsert, 0, len(order))
	for _, aggregate := range order {
		lastReadSeq := aggregate.visibleStartSeq
		if aggregate.latestSenderSeq > lastReadSeq {
			lastReadSeq = aggregate.latestSenderSeq
		}
		rows = append(rows, model.StateUpsert{
			UserID:          aggregate.key.userID,
			ConversationID:  aggregate.key.conversationID,
			LastReadSeq:     lastReadSeq,
			VisibleStartSeq: aggregate.visibleStartSeq,
			ReadAdvanceSeq:  aggregate.latestSenderSeq,
		})
	}
	return rows
}

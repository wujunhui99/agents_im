// Package stateapply applies the messages write path's deferred state rows
// (issue #704 P1, coalescing added in issue #704 perf round2, lazy first-insert
// only in issue #704 P1 lazy-state).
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
// Lazy-state shape: a message no longer rewrites every recipient's state row.
// The batch writes exactly two things per conversation:
//
//  1. ONE multi-row INSERT ... ON CONFLICT DO NOTHING that creates the state rows
//     that do not exist yet (first message of a participant), and
//  2. one UPDATE per (conversation, sender) that advances the sender's own read
//     pointer with greatest(last_read_seq, seq).
//
// Recipients' existing rows are therefore never touched again: no new tuple
// version, no new WAL, and no `updated_at` churn. Unread still reads the same
// columns, so the read path is unchanged: unread = max_seq -
// greatest(last_read_seq, visible_start_seq).
//
// Coalescing (kept from round2): one row per (conversation, user) per batch.
//   - visible_start_seq is seeded from the FIRST event of the batch that touches
//     the user (group: seq-1, single: 0). That is "the largest seq before the
//     user became visible", so a new member does not inherit history. Seeding
//     from the batch's latest seq instead would push the same batch's earlier
//     messages out of the visible window and undercount unread.
//   - the sender advance takes the greatest seq seen for that user as sender, so
//     out-of-order batches never rewind it.
//
// Idempotency (required: a failed batch is retried from the start, and the read
// path may also replay an event after an idempotent send retry):
//   - INSERT ... ON CONFLICT DO NOTHING never changes an existing row, so a
//     replay is a no-op for it;
//   - the sender UPDATE uses greatest(...), so re-running it never rewinds
//     last_read_seq;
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
	plan := coalesceStateRows(events)
	return a.messages.Transact(ctx, func(ctx context.Context, session sqlx.Session) error {
		threads := a.threads.WithSession(session)
		states := a.states.WithSession(session)
		// First insert only: one statement for every (user, conversation) of the
		// batch; existing rows are skipped by ON CONFLICT DO NOTHING.
		if err := states.InsertStates(ctx, plan.rows); err != nil {
			return err
		}
		// Then advance the senders' own read pointers. Insert runs first so a
		// brand-new sender row exists for the UPDATE to hit.
		for _, advance := range plan.advances {
			if err := states.AdvanceReadSeq(ctx, advance.userID, advance.conversationID, advance.seq); err != nil {
				return err
			}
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
// batch before they are folded into a single StateInsert.
type stateAggregate struct {
	key             stateKey
	visibleStartSeq int64 // seed for INSERT; from the first event touching the user
	latestSenderSeq int64 // greatest seq where this user is the sender
}

// readAdvance is one sender's read-pointer advance inside a batch. There is at
// most one per (conversation, sender), carrying the greatest seq of the batch.
type readAdvance struct {
	conversationID string
	userID         string
	seq            int64
}

// statePlan is the coalesced batch: rows to first-insert and senders to advance.
type statePlan struct {
	rows     []model.StateInsert
	advances []readAdvance
}

// coalesceStateRows folds the batch into at most one insert row and at most one
// read advance per (sender, conversation). The slice order follows first
// appearance so the generated SQL is deterministic.
func coalesceStateRows(events []pipeline.StateEvent) statePlan {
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
			// (a new row's visible window must cover the whole batch).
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

	plan := statePlan{
		rows:     make([]model.StateInsert, 0, len(order)),
		advances: make([]readAdvance, 0, len(order)),
	}
	for _, aggregate := range order {
		plan.rows = append(plan.rows, model.StateInsert{
			UserID:          aggregate.key.userID,
			ConversationID:  aggregate.key.conversationID,
			VisibleStartSeq: aggregate.visibleStartSeq,
		})
		if aggregate.latestSenderSeq > 0 {
			plan.advances = append(plan.advances, readAdvance{
				conversationID: aggregate.key.conversationID,
				userID:         aggregate.key.userID,
				seq:            aggregate.latestSenderSeq,
			})
		}
	}
	return plan
}

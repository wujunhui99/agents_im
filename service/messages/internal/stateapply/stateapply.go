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
// Lazy-state shape: a message no longer rewrites any read pointer. The batch
// writes exactly one thing per conversation:
//
//	ONE multi-row INSERT ... ON CONFLICT DO NOTHING that creates the state rows
//	that do not exist yet (first message of a participant).
//
// Existing rows are therefore never touched by a send: no new tuple version, no
// new WAL, and no `updated_at` churn. In particular the SENDER's has_read_seq is
// NOT advanced by its own send (issue #704 MCP e2e B1): doing so used to jump
// the watermark over the peer's unread messages and silently clear them. The
// read watermark is advanced only by mark_conversation_read; the read path is
// unchanged: unread = max_seq - greatest(last_read_seq, visible_start_seq).
//
// Coalescing (kept from round2): one row per (conversation, user) per batch.
//   - visible_start_seq is seeded from the FIRST event of the batch that touches
//     the user (group: seq-1, single: 0). That is "the largest seq before the
//     user became visible", so a new member does not inherit history. Seeding
//     from the batch's latest seq instead would push the same batch's earlier
//     messages out of the visible window and undercount unread.
//   - no read advance is emitted at all, so no ordering can move the watermark.
//
// Conversation projection coalescing (issue #704 state-fanout): the deferred
// conversation_threads last-message UPDATE used to run once per EVENT, so a
// 32-event batch of one group cost 32 UPDATEs on the same row. The batch now
// folds the events per conversation first and runs exactly ONE UPDATE per
// conversation, carrying that conversation's greatest seq and its server_msg_id /
// send_time. A batch that spans C conversations therefore costs C UPDATEs, not
// len(events). The statement keeps its `max_seq = $seq` guard, so it is still a
// no-op when a newer commit already owns the preview: selecting the greatest seq
// is equivalent to `greatest(max_seq, ...)` and cannot rewind.
//
// Idempotency (required: a failed batch is retried from the start, and the read
// path may also replay an event after an idempotent send retry):
//   - InsertStates is INSERT ... ON CONFLICT DO NOTHING, so a replay never
//     changes an existing row;
//   - UpdateAfterMessage is guarded by max_seq = seq, so a replayed or out-of-order
//     event cannot move the conversation preview back to an older message.
package stateapply

import (
	"context"
	"time"

	"github.com/wujunhui99/agents_im/pkg/observability"
	"github.com/wujunhui99/agents_im/service/messages/internal/model"
	"github.com/wujunhui99/agents_im/service/messages/internal/pipeline"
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
func (a *Applier) ApplyBatch(ctx context.Context, events []pipeline.StateEvent) (err error) {
	if len(events) == 0 {
		return nil
	}
	plan := coalesceStateRows(events)
	updates := coalesceConversationUpdates(events)
	// Per-attempt observability: the state lane retries a failed batch from the
	// start, so every attempt reports what it carried and how it ended.
	observability.ObserveStateBatch(len(events), len(plan.rows), len(updates))
	for i := range events {
		observability.ObserveFanoutRecipients(len(events[i].VisibleUserIDs))
	}
	started := time.Now()
	defer func() {
		result := "applied"
		if err != nil {
			result = "failed"
		}
		observability.ObserveStateApplyDuration(time.Since(started), result)
	}()

	err = a.messages.Transact(ctx, func(ctx context.Context, session sqlx.Session) error {
		threads := a.threads.WithSession(session)
		states := a.states.WithSession(session)
		// First insert only: one statement for every (user, conversation) of the
		// batch; existing rows are skipped by ON CONFLICT DO NOTHING. Large
		// batches are chunked by the model to stay under the bind-parameter cap.
		if err := states.InsertStates(ctx, plan.rows); err != nil {
			return err
		}
		// No read-pointer update here: the sender's own send must never advance
		// has_read_seq (B1). mark_conversation_read is the only writer.
		//
		// One UPDATE per conversation, not per event. events of one conversation
		// have already been folded to their greatest seq + its projection.
		for _, update := range updates {
			if err := threads.UpdateAfterMessage(ctx, update.conversationID, update.serverMsgID, update.seq, update.sendTime); err != nil {
				return err
			}
		}
		return nil
	})
	return err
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
}

// statePlan is the coalesced batch: one insert row per (user, conversation).
type statePlan struct {
	rows []model.StateInsert
}

// coalesceStateRows folds the batch into at most one insert row per (user,
// conversation). The slice order follows first appearance so the generated SQL
// is deterministic.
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
		// the sender-only path explicit: it inserts visible_start_seq = 0.
		ensure(event.ConversationID, event.SenderID, 0)
	}

	plan := statePlan{rows: make([]model.StateInsert, 0, len(order))}
	for _, aggregate := range order {
		plan.rows = append(plan.rows, model.StateInsert{
			UserID:          aggregate.key.userID,
			ConversationID:  aggregate.key.conversationID,
			VisibleStartSeq: aggregate.visibleStartSeq,
		})
	}
	return plan
}

// conversationUpdate is the folded conversation_threads projection of one
// conversation: the greatest seq in the batch and the message that owns it.
type conversationUpdate struct {
	conversationID string
	serverMsgID    string
	seq            int64
	sendTime       time.Time
}

// coalesceConversationUpdates folds the batch into at most one UPDATE per
// conversation, keeping the greatest seq (and its server_msg_id / send_time).
// The order follows first appearance so the statements are deterministic.
//
// Events of one conversation arrive in commit order on a state shard, but a
// retried batch or the inline fallback may replay them; equal seqs keep the first
// event (the idempotent send path returns the same server_msg_id for a replay),
// so the result is deterministic either way.
func coalesceConversationUpdates(events []pipeline.StateEvent) []conversationUpdate {
	index := make(map[string]int, len(events))
	updates := make([]conversationUpdate, 0, len(events))
	for _, event := range events {
		if at, ok := index[event.ConversationID]; ok {
			if event.Seq > updates[at].seq {
				updates[at].serverMsgID = event.ServerMsgID
				updates[at].seq = event.Seq
				updates[at].sendTime = event.SendTime
			}
			continue
		}
		index[event.ConversationID] = len(updates)
		updates = append(updates, conversationUpdate{
			conversationID: event.ConversationID,
			serverMsgID:    event.ServerMsgID,
			seq:            event.Seq,
			sendTime:       event.SendTime,
		})
	}
	return updates
}

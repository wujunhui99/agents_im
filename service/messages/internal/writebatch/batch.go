// Package writebatch implements per-conversation group commit for the messages
// write path (issue #704 P1 剩余项：批量 seq 分配 + 多行 insert）。
//
// Before this package every SendMessage opened its own transaction and ran
// `update conversation_threads set max_seq = max_seq + 1 returning max_seq`
// followed by a single-row `insert into messages`. Under a hot conversation that
// serialises N transactions on the same row lock and pays N round trips for a
// stream that could share one. Here concurrent requests of ONE conversation are
// folded into one transaction:
//
//	update ... set max_seq = max_seq + N returning max_seq   -- reserve [last-N+1, last]
//	insert into messages (...) values (...),(...)             -- one multi-row insert
//
// Guarantees (all covered by tests):
//
//   - seq is unique and strictly increasing per conversation. With the default
//     Config.SegmentSize = 0 the seq stream is also contiguous and gap-free: the
//     range is reserved by a single row-locking UPDATE inside the insert
//     transaction, so a failed batch rolls the reservation back and the next
//     batch reuses those numbers. With SegmentSize > 0 seqs are pre-allocated in
//     blocks and holes become possible (see below);
//   - the idempotency key (sender_account_id, client_msg_id) stays unique: a
//     replay is resolved by one batched SELECT and returns the ORIGINAL row; a
//     duplicate that races past the SELECT is resolved after the 23505 and the
//     rest of the batch is retried without reusing its seq range;
//   - partial failure rolls back the whole batch: seq reservation and the
//     multi-row insert share one transaction;
//   - no added latency without concurrency: a request that finds no other queued
//     request for its conversation executes immediately, without waiting for the
//     window. Only a batch that already holds ≥2 requests is grown, for at most
//     Config.Window (default 3ms; the single-message path never waits) or
//     Config.MaxBatch.
//
// Optional seq segments (Config.SegmentSize, default 0 = off). Every batch
// normally runs `update conversation_threads set max_seq = max_seq + N returning
// max_seq`, which serialises all writes of one conversation on that row lock.
// With SegmentSize > 0 the batcher reserves a block of SegmentSize seqs once and
// hands later batches out of it from memory (one block per conversation, mutex
// protected), so the allocation UPDATE runs once per block instead of once per
// batch. No API change: the ACK still carries the real seq of every row and the
// multi-row INSERT still shares the batch transaction.
//
// The reserved block lives in its own column. conversation_threads has two
// watermarks: reserved_seq (the reserved upper bound, advanced only by
// ReserveSeqRange) and max_seq (the greatest WRITTEN seq, advanced in the batch
// transaction by AdvanceMaxSeq after the rows are inserted). Read paths
// (unreadCount, maxSeq, lastMessage, markRead's upper bound) keep reading
// max_seq, so turning segments on no longer inflates unread counts or freezes
// the conversation preview. Without segments AllocateSeqRange advances max_seq
// directly, so max_seq continues to equal the last written seq.
//
// The cost is holes: a process that exits with an unconsumed block wastes its
// remainder (at most SegmentSize-1 seqs) and a batch larger than the block's
// remainder abandons that remainder and starts a new block, so some seq numbers
// (and the reserved watermark) skip ahead. Seqs stay unique (each block is
// disjoint) while max_seq stays continuous with the written rows: every
// committed batch advances it to its own greatest written seq, so clients that
// pull by seq < max_seq never miss a message. With several
// replicas commits of different instances may interleave; a late batch from an
// older block still writes its rows but cannot move max_seq backwards
// (greatest), which is exactly the same "seq order may differ from commit order"
// caveat as before.
//
// The block reservation runs inside the same transaction as the rows it serves:
// a rolled-back batch also rolls back the block it just reserved, and the block
// only becomes visible to later batches after that transaction commits.
//
// Optional Redis seq allocation (issue #704 方案 B, Config.SeqAllocator).
// When a SeqAllocator is configured the batch takes its range from
// `INCRBY <KeyPrefix><conversation_id> N` instead of the conversation-row
// UPDATE. INCRBY is atomic across instances, so disjoint ranges are guaranteed
// even for several messages replicas writing the same conversation; the batch
// still inserts the rows and advances max_seq in ONE Postgres transaction, so
// the read model (max_seq / unread / preview / markRead bound) keeps seeing
// only written messages. Two consequences are deliberate and documented:
//
//   - INCRBY is never rolled back. A batch whose INSERT fails (or a retry after
//     a duplicate race) leaves a hole: the seqs are consumed, max_seq is not
//     advanced, and the next successful batch jumps over them. Seq uniqueness
//     survives; contiguity does not. That is strictly weaker than the default
//     Postgres path (which gives the range back on rollback) and is the price
//     of a counter that cannot participate in the transaction;
//   - the conversation row is still written: AdvanceMaxSeq runs in the same
//     transaction after the INSERT (`max_seq = greatest(max_seq, $2)`), which
//     takes the conversation row lock until commit. Redis removes the
//     allocation bottleneck, not the row lock. It is not asynchronous: an
//     asynchronous watermark could publish max_seq ahead of committed rows and
//     make a pull skip messages, so it is intentionally not implemented.
//
// Idempotent replay does not consume a seq: the batch resolves existing
// (sender_account_id, client_msg_id) rows with one SELECT before allocating and
// only the remaining fresh rows get a range. A duplicate that races past that
// SELECT and hits the unique index is resolved by the retry path; its range is
// already spent (hole) but it is never written twice.
//
// The batch transaction runs on its own bounded context rather than the caller's:
// one client disconnecting must not abort rows that other callers' requests in
// the same batch depend on. A canceled caller gets ctx.Err() only when its request
// could still be removed from the queue; otherwise it receives the committed
// result (idempotency makes the client's retry safe either way).
package writebatch

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/zeromicro/go-zero/core/stores/sqlx"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/observability"
	"github.com/wujunhui99/agents_im/service/messages/internal/model"
)

const (
	// DefaultWindow is how long the first batch of a run may wait to grow when
	// concurrency is already visible. It is only paid by requests that already
	// found another queued request of the same conversation; a lone send executes
	// immediately (issue #704 perf round2 raised 1ms -> 3ms to fold more sends).
	DefaultWindow = 3 * time.Millisecond
	// DefaultMaxBatch is the maximum number of messages one transaction writes.
	DefaultMaxBatch = 32
	// DefaultTxTimeout bounds one batch transaction.
	DefaultTxTimeout = 5 * time.Second
	// DefaultAttempts bounds how many times one batch is tried (idempotency race
	// or serialization/deadlock errors).
	DefaultAttempts = 3
	// retryBackoff is the pause before retrying a serialization/deadlock failure.
	retryBackoff = 10 * time.Millisecond

	pgSerializationFailure = "40001"
	pgDeadlockDetected     = "40P01"
)

// Item is one message to persist. Row must carry every messages column except
// Seq; the batcher fills Seq from the conversation's reserved range.
type Item struct {
	Row *model.Messages
	// Conversation carries the conversation's immutable attributes; the row is
	// created on first write. Every item of one batch must agree on ChatType and
	// GroupID (single-chat user order is normalised by the model, so A→B and B→A
	// are the same conversation).
	Conversation model.UpsertConversationParams
}

// Result is the committed outcome of one Item.
type Result struct {
	Row *model.Messages
	// Deduplicated means the idempotency key already existed with the same
	// payload hash: Row is the originally committed message, not a new one.
	Deduplicated bool
}

// Config configures a Batcher. Zero values fall back to the defaults above.
// A negative Window disables the growth wait entirely (always fast path).
type Config struct {
	Window    time.Duration
	MaxBatch  int
	TxTimeout time.Duration
	Attempts  int
	// SegmentSize enables Postgres seq segment pre-allocation. 0 (default) keeps
	// the per-batch `update ... max_seq + N` exact behaviour. >0 reserves one
	// block of SegmentSize seqs per conversation and hands batches out of it, so
	// the reservation UPDATE runs once per block. It should be >= MaxBatch (the
	// service config rejects smaller values); a batch that does not fit the
	// configured size falls back to the per-batch allocation as a defence.
	// Either way the segment only advances reserved_seq: max_seq is advanced in
	// the same transaction to the greatest seq this batch actually wrote, so the
	// read paths keep seeing the last written seq (see the package comment).
	SegmentSize int

	// SeqAllocator, when non-nil, takes the batch's seq range from an external
	// atomic counter (Redis INCRBY, see the seqalloc package) instead of the
	// conversation row. SeqAllocatorFallback decides what a failed allocation
	// does.
	//
	// SegmentSize is ignored on the Redis path (INCRBY already hands out a
	// contiguous range per batch, so there is nothing to pre-allocate); only a
	// SeqAllocatorFallback batch may still use in-memory segments. The batch
	// always calls EnsureConversation and AdvanceMaxSeq in its transaction (see
	// the package comment).
	SeqAllocator SeqAllocator
	// SeqAllocatorFallback makes a failed SeqAllocator allocation fall back to
	// the Postgres conversation-row allocator for that batch instead of failing
	// the send (SeqAllocator.OnRedisError=fallback_postgres). The fallback range
	// may be lower or higher than the Redis counter; uniqueness holds because it
	// comes from the row's max_seq, but the seq stream can jump.
	SeqAllocatorFallback bool
}

// SeqAllocator allocates count consecutive seqs for one conversation and
// returns the FIRST seq of the range. It may be called from several goroutines
// and from several processes; implementations must hand out disjoint ranges.
// *seqalloc.Redis implements it with INCRBY.
type SeqAllocator interface {
	Allocate(ctx context.Context, conversationID string, count int) (first int64, err error)
}

// SeqAllocatorSyncer is the extra capability Config.SeqAllocatorFallback needs.
// After the Postgres row allocated a range, SyncAtLeast raises the external
// counter so a recovered allocator can never reissue one of those seqs (which
// would collide with the messages (conversation_id, seq) unique index). A
// fallback without this capability is refused: correctness is not negotiable,
// and the default fail mode is the alternative.
type SeqAllocatorSyncer interface {
	SyncAtLeast(ctx context.Context, conversationID string, seq int64) error
}

func (c Config) withDefaults() Config {
	if c.Window == 0 {
		c.Window = DefaultWindow
	}
	if c.MaxBatch <= 0 {
		c.MaxBatch = DefaultMaxBatch
	}
	if c.MaxBatch < 1 {
		c.MaxBatch = 1
	}
	if c.TxTimeout <= 0 {
		c.TxTimeout = DefaultTxTimeout
	}
	if c.Attempts <= 0 {
		c.Attempts = DefaultAttempts
	}
	// A negative block size is meaningless; the service config rejects it before
	// this point, tests may construct it directly.
	if c.SegmentSize < 0 {
		c.SegmentSize = 0
	}
	return c
}

// Batcher is safe for concurrent use. When a conversation goes from idle to busy,
// the first caller starts one run goroutine for it; that goroutine serves every
// queued request of the conversation and exits as soon as the queue is empty.
// Callers only wait for their OWN request, never for the queue to drain.
type Batcher struct {
	messages model.MessagesModel
	threads  model.ConversationThreadsModel
	cfg      Config

	mu    sync.Mutex
	convs map[string]*collector

	// segments holds the unconsumed part of each conversation's reserved seq
	// block. It is nil when SegmentSize is 0. Only the conversation's single run
	// goroutine takes from a segment, so the mutex protects the map against
	// concurrent conversations, not two batches of the same conversation.
	segmentsMu sync.Mutex
	segments   map[string]*seqSegment
}

// seqSegment is the unconsumed part of one reserved block of seqs.
// [next, high] are still unused; next > high means the block is exhausted.
type seqSegment struct {
	next int64
	high int64
}

// seqReservation is one batch's first seq plus the segment state that becomes
// valid after the batch transaction commits. Publishing it before the commit
// would hand out seqs from a block the database rolled back.
type seqReservation struct {
	first int64
	// count is the number of seqs reserved (one per fresh row).
	count int
	// advance is true when the allocator did not advance max_seq itself, so the
	// batch must call AdvanceMaxSeq after the INSERT: the segment path (which
	// only advances reserved_seq) and the Redis path (which advances nothing in
	// Postgres). The default Postgres path advances max_seq inside
	// AllocateSeqRange and leaves this false.
	advance bool
	// redis marks a reservation that came from Config.SeqAllocator, so a
	// rolled-back transaction can be reported as permanent holes.
	redis bool
	// segment is false for the per-batch fallback (SegmentSize = 0 or a batch
	// larger than the block), whose in-memory state must not change.
	segment bool
	next    int64
	high    int64
}

// collector holds one conversation's queued requests and its run state.
type collector struct {
	pending []*request
	running bool
	// wake is signalled when a request is appended so a growing batch can stop
	// waiting early; buffered so signalling never blocks.
	wake chan struct{}
}

type request struct {
	item   Item
	result Result
	err    error
	// duplicateOf points at the batch's leader for the same idempotency key, so
	// two concurrent identical sends share one inserted row.
	duplicateOf *request
	done        chan struct{}
	// noGrow marks a request that arrived as part of an already-complete batch
	// (SubmitBatch): the run must not wait for the growth window when the batch
	// starts with one, because the caller already delivered the whole group.
	noGrow bool
}

// New builds a Batcher. Both models are required: the seq range comes from the
// conversation row and the rows go into messages.
func New(messages model.MessagesModel, threads model.ConversationThreadsModel, cfg Config) (*Batcher, error) {
	if messages == nil {
		return nil, errors.New("writebatch requires a messages model")
	}
	if threads == nil {
		return nil, errors.New("writebatch requires a conversation threads model")
	}
	batcher := &Batcher{
		messages: messages,
		threads:  threads,
		cfg:      cfg.withDefaults(),
		convs:    make(map[string]*collector),
	}
	if batcher.cfg.SegmentSize > 0 {
		batcher.segments = make(map[string]*seqSegment)
	}
	return batcher, nil
}

// Submit persists one message and returns its committed row (or the original row
// when the idempotency key was already used with the same payload hash).
func (b *Batcher) Submit(ctx context.Context, item Item) (Result, error) {
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	if err := validateItem(item); err != nil {
		return Result{}, err
	}
	conversationID := item.Row.ConversationId

	b.mu.Lock()
	conversation := b.convs[conversationID]
	if conversation == nil {
		conversation = &collector{wake: make(chan struct{}, 1)}
		b.convs[conversationID] = conversation
	}
	req := &request{item: item, done: make(chan struct{})}
	conversation.pending = append(conversation.pending, req)
	start := !conversation.running
	if start {
		conversation.running = true
	}
	b.mu.Unlock()

	// Wake a run that is growing its first batch. Buffered + non-blocking: a stale
	// token only costs one extra loop iteration.
	select {
	case conversation.wake <- struct{}{}:
	default:
	}

	if start {
		// The run must not live in this caller's goroutine: under sustained load the
		// queue is never empty, and a synchronous run would hold this caller's RPC
		// open until a lull even though its own message is already committed.
		go b.run(conversationID, conversation)
	}

	select {
	case <-req.done:
	case <-ctx.Done():
		// The request can still be withdrawn if the run has not taken it yet; if
		// it is already inside a transaction, wait for the committed outcome.
		if b.removePending(conversationID, conversation, req) {
			return Result{}, ctx.Err()
		}
		<-req.done
	}
	if req.err != nil {
		return Result{}, req.err
	}
	return req.result, nil
}

// SubmitBatch persists an ordered group of messages that all belong to ONE
// conversation and waits for every result. It is the async-write consumer's
// entry point: a stream batch is grouped by conversation, so the group is queued
// under one lock and drained FIFO — the seqs are allocated in the same order the
// entries were read from the stream, no foreign request can interleave inside the
// group, and a group larger than the batch cap is committed as consecutive
// transactions of the same run (seqs stay ordered and contiguous).
//
// The returned slice is in the same order as items. A replayed item (same
// (sender_id, client_msg_id) and payload) resolves to the original row with
// Deduplicated=true, so at-least-once stream delivery never writes twice.
//
// Cancellation: ctx is checked before the group is queued. Once queued, the
// call waits for the committed outcome even if ctx is cancelled — a timeout must
// never report failure for rows that are being committed (the caller's replay is
// idempotent either way).
func (b *Batcher) SubmitBatch(ctx context.Context, items []Item) ([]Result, error) {
	if len(items) == 0 {
		return nil, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	for _, item := range items {
		if err := validateItem(item); err != nil {
			return nil, err
		}
	}
	conversationID := items[0].Row.ConversationId

	requests := make([]*request, len(items))
	for i := range items {
		requests[i] = &request{item: items[i], done: make(chan struct{}), noGrow: true}
	}
	if err := checkConversationConsistency(requests); err != nil {
		return nil, err
	}
	for _, req := range requests {
		if req.item.Row.ConversationId != conversationID {
			return nil, fmt.Errorf("writebatch batch mixes conversations %q and %q", conversationID, req.item.Row.ConversationId)
		}
	}

	b.mu.Lock()
	conversation := b.convs[conversationID]
	if conversation == nil {
		conversation = &collector{wake: make(chan struct{}, 1)}
		b.convs[conversationID] = conversation
	}
	conversation.pending = append(conversation.pending, requests...)
	start := !conversation.running
	if start {
		conversation.running = true
	}
	b.mu.Unlock()

	select {
	case conversation.wake <- struct{}{}:
	default:
	}
	if start {
		go b.run(conversationID, conversation)
	}

	for _, req := range requests {
		<-req.done
	}

	results := make([]Result, len(requests))
	for i, req := range requests {
		if req.err != nil {
			return nil, req.err
		}
		results[i] = req.result
	}
	return results, nil
}

// run drains one conversation's queue until it is empty, then marks the
// collector idle and evicts it. The first batch of a run may wait briefly to grow
// (only when ≥2 requests are already queued); later batches are already the
// accumulation produced by the previous transaction and execute immediately.
// It runs in its own goroutine and exits with the queue (no lifecycle to manage).
func (b *Batcher) run(conversationID string, conversation *collector) {
	first := true
	for {
		b.mu.Lock()
		batch := takePendingLocked(conversation, b.cfg.MaxBatch)
		if len(batch) == 0 {
			if b.convs[conversationID] == conversation {
				delete(b.convs, conversationID)
			}
			conversation.running = false
			b.mu.Unlock()
			return
		}
		b.mu.Unlock()

		if first && len(batch) > 1 && b.cfg.Window > 0 && len(batch) < b.cfg.MaxBatch && !batch[0].noGrow {
			batch = b.grow(conversation, batch)
		}
		first = false

		b.execute(conversationID, batch)
		for _, req := range batch {
			close(req.done)
		}
	}
}

// grow waits for more requests of the same conversation, bounded by the window
// and the batch size. Callers only reach it when concurrency is already visible,
// so the idle path never waits.
func (b *Batcher) grow(conversation *collector, batch []*request) []*request {
	deadline := time.Now().Add(b.cfg.Window)
	for len(batch) < b.cfg.MaxBatch {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			break
		}
		timer := time.NewTimer(remaining)
		select {
		case <-conversation.wake:
			timer.Stop()
		case <-timer.C:
			timer.Stop()
			return b.takePending(conversation, batch)
		}
		batch = b.takePending(conversation, batch)
	}
	return batch
}

func (b *Batcher) takePending(conversation *collector, batch []*request) []*request {
	b.mu.Lock()
	batch = append(batch, takePendingLocked(conversation, b.cfg.MaxBatch-len(batch))...)
	b.mu.Unlock()
	return batch
}

// takePendingLocked removes at most limit queued requests. The caller must hold
// b.mu. The returned slice never aliases the remaining queue, so later appends
// cannot overwrite it.
func takePendingLocked(conversation *collector, limit int) []*request {
	if limit <= 0 || len(conversation.pending) == 0 {
		return nil
	}
	taken := limit
	if taken > len(conversation.pending) {
		taken = len(conversation.pending)
	}
	batch := conversation.pending[:taken]
	rest := conversation.pending[taken:]
	if len(rest) == 0 {
		conversation.pending = nil
		return batch
	}
	conversation.pending = append([]*request(nil), rest...)
	return batch
}

// removePending withdraws a request that is still queued. It returns false when
// the run already took the request (then its outcome must be awaited).
func (b *Batcher) removePending(conversationID string, conversation *collector, req *request) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.convs[conversationID] != conversation {
		return false
	}
	for i, candidate := range conversation.pending {
		if candidate == req {
			conversation.pending = append(conversation.pending[:i], conversation.pending[i+1:]...)
			return true
		}
	}
	return false
}

// execute commits one batch, retrying the part that is still unresolved after a
// duplicate race or a serialization failure.
func (b *Batcher) execute(conversationID string, batch []*request) {
	pending := batch
	for attempt := 1; attempt <= b.cfg.Attempts; attempt++ {
		// A rolled-back transaction leaves no valid per-request outcome.
		for _, req := range pending {
			req.result = Result{}
			req.err = nil
			req.duplicateOf = nil
		}

		err := b.executeOnce(conversationID, pending)
		if err == nil {
			return
		}
		if model.IsPostgresUniqueViolation(err) {
			rest, resolveErr := b.resolveDuplicates(pending)
			if resolveErr != nil {
				failAll(pending, err)
				return
			}
			if len(rest) == 0 {
				return
			}
			pending = rest
			if attempt == b.cfg.Attempts {
				failAll(pending, err)
				return
			}
			continue
		}
		if !isRetryableTransactionError(err) {
			failAll(pending, err)
			return
		}
		if attempt == b.cfg.Attempts {
			failAll(pending, err)
			return
		}
		time.Sleep(retryBackoff * time.Duration(attempt))
	}
}

// executeOnce runs the whole batch in one transaction.
func (b *Batcher) executeOnce(conversationID string, batch []*request) error {
	ctx, cancel := context.WithTimeout(context.Background(), b.cfg.TxTimeout)
	defer cancel()

	keys := make([]model.IdempotencyKey, len(batch))
	for i, req := range batch {
		keys[i] = model.IdempotencyKey{
			SenderID:    req.item.Row.SenderAccountId,
			ClientMsgID: req.item.Row.ClientMsgId,
		}
	}
	if err := checkConversationConsistency(batch); err != nil {
		return err
	}
	conversation := batch[0].item.Conversation

	written := 0
	var reservation *seqReservation
	err := b.messages.Transact(ctx, func(ctx context.Context, session sqlx.Session) error {
		msgs := b.messages.WithSession(session)
		threads := b.threads.WithSession(session)

		existing, err := msgs.FindByIdempotencyKeys(ctx, keys)
		if err != nil {
			return err
		}

		// One inserted row per idempotency key: two concurrent sends carrying the
		// same key must not collide with each other inside the same INSERT.
		leaders := make(map[model.IdempotencyKey]*request, len(batch))
		fresh := make([]*request, 0, len(batch))
		for i, req := range batch {
			key := keys[i]
			if row, ok := existing[key]; ok {
				applyExisting(req, row)
				continue
			}
			if leader, ok := leaders[key]; ok {
				req.duplicateOf = leader
				continue
			}
			leaders[key] = req
			fresh = append(fresh, req)
		}
		if len(fresh) == 0 {
			return nil
		}

		reservation, err = b.reserveSeq(ctx, threads, conversationID, conversation, len(fresh))
		if err != nil {
			return err
		}
		firstSeq := reservation.first

		rows := make([]*model.Messages, len(fresh))
		for i, req := range fresh {
			row := *req.item.Row
			row.Seq = firstSeq + int64(i)
			rows[i] = &row
		}
		inserted, err := msgs.InsertBatchReturning(ctx, rows)
		if err != nil {
			return err
		}
		byMessageID := make(map[int64]*model.Messages, len(inserted))
		for _, row := range inserted {
			byMessageID[row.MessageId] = row
		}
		for _, req := range fresh {
			row, ok := byMessageID[req.item.Row.MessageId]
			if !ok {
				return fmt.Errorf("insert batch returned no row for message_id=%d", req.item.Row.MessageId)
			}
			req.result = Result{Row: row}
			written++
		}

		// The rows are in: move the WRITTEN watermark to this batch's greatest seq.
		// Segments only ever advanced reserved_seq and Redis INCRBY advances
		// nothing in Postgres, so without this max_seq would lag behind and read
		// paths (unread / preview / markRead bound) would stop at the previous
		// batch. Same transaction as the insert: a rollback takes the max_seq bump
		// with it, and a late batch from an older block cannot move the watermark
		// backwards (greatest in AdvanceMaxSeq). The UPDATE still takes the
		// conversation row lock until commit — Redis removes the allocation
		// bottleneck, not this row lock.
		if reservation.advance {
			if err := threads.AdvanceMaxSeq(ctx, conversationID, firstSeq+int64(len(fresh))-1); err != nil {
				return err
			}
		}

		// Siblings of an inserted leader share its committed row.
		for _, req := range batch {
			if req.duplicateOf == nil {
				continue
			}
			leader := req.duplicateOf
			if leader.err != nil {
				req.err = leader.err
				continue
			}
			if req.item.Row.PayloadHash != leader.item.Row.PayloadHash {
				req.err = apperror.AlreadyExists("idempotency conflict")
				continue
			}
			req.result = Result{Row: leader.result.Row, Deduplicated: true}
		}
		return nil
	})
	if err != nil {
		// A Redis range is spent even though the transaction rolled back: INCRBY
		// cannot be undone without risking a duplicate seq. Count the permanent
		// holes so an operator can see them (migration: pull clients must not
		// assume seq contiguity).
		if reservation != nil && reservation.redis {
			observability.RecordSeqAllocatorWastedSeqs(int64(reservation.count))
		}
		return err
	}
	b.installSeqReservation(conversationID, reservation)
	observability.ObserveWriteBatch(written)
	return nil
}

// reserveSeq hands out count consecutive seqs for one batch and must be called
// inside the batch transaction. With segments enabled it serves the batch from
// the conversation's in-memory block, reserving a new block (one ReserveSeqRange
// UPDATE) only when the current one cannot cover the batch. The returned
// reservation is installed by the caller after commit, so a rolled-back
// transaction cannot publish a block the database did not reserve.
//
// Reservation never advances max_seq; the caller advances the written watermark
// with AdvanceMaxSeq once the rows are inserted (see executeOnce).
//
// With Config.SeqAllocator set the range comes from that allocator (Redis
// INCRBY) and this function only ensures the conversation row exists (the
// batch's AdvanceMaxSeq needs it). A failed allocation either fails the batch
// (default) or falls through to the Postgres path below
// (Config.SeqAllocatorFallback).
func (b *Batcher) reserveSeq(ctx context.Context, threads model.ConversationThreadsModel, conversationID string, conversation model.UpsertConversationParams, count int) (*seqReservation, error) {
	if b.cfg.SeqAllocator == nil {
		return b.reservePostgresSeq(ctx, threads, conversationID, conversation, count)
	}

	reservation, err := b.reserveRedisSeq(ctx, threads, conversationID, conversation, count)
	if err == nil {
		return reservation, nil
	}
	observability.RecordSeqAllocatorError()
	if !b.cfg.SeqAllocatorFallback {
		return nil, fmt.Errorf("seq allocator: %w", err)
	}

	// fallback_postgres: the batch is still written, from the row's max_seq.
	// The Redis range, if INCRBY had already applied, stays a hole. More
	// importantly the row can now be ahead of the Redis counter, so the counter
	// must be raised to the reserved upper bound before anyone uses it again —
	// otherwise a recovered Redis would hand out a seq that already has a row
	// (the unique index would reject it and wedge the conversation). When the
	// counter cannot be reconciled the batch fails rather than risk that.
	syncer, ok := b.cfg.SeqAllocator.(SeqAllocatorSyncer)
	if !ok {
		return nil, fmt.Errorf("seq allocator: fallback_postgres requires a reconcilable allocator (SyncAtLeast): %w", err)
	}
	reservation, fallbackErr := b.reservePostgresSeq(ctx, threads, conversationID, conversation, count)
	if fallbackErr != nil {
		return nil, fallbackErr
	}
	if syncErr := syncer.SyncAtLeast(ctx, conversationID, reservation.highWatermark()); syncErr != nil {
		return nil, fmt.Errorf("seq allocator fallback: cannot raise redis counter to %d: %w", reservation.highWatermark(), syncErr)
	}
	observability.RecordSeqAllocatorFallback()
	return reservation, nil
}

// reservePostgresSeq is the historical allocation: one row-locking UPDATE (plus
// optional in-memory segments). It is used unchanged when no external allocator
// is configured and as the fallback when Redis allocation fails.
func (b *Batcher) reservePostgresSeq(ctx context.Context, threads model.ConversationThreadsModel, conversationID string, conversation model.UpsertConversationParams, count int) (*seqReservation, error) {
	if b.cfg.SegmentSize > 0 && count <= b.cfg.SegmentSize {
		b.segmentsMu.Lock()
		segment := b.segments[conversationID]
		if segment != nil && segment.high-segment.next+1 >= int64(count) {
			reservation := &seqReservation{
				first:   segment.next,
				count:   count,
				advance: true,
				segment: true,
				next:    segment.next + int64(count),
				high:    segment.high,
			}
			b.segmentsMu.Unlock()
			return reservation, nil
		}
		b.segmentsMu.Unlock()

		// First write of the conversation (or a stale block): make sure the row
		// exists, then reserve a fresh block. This is the only allocation
		// statement per block; later batches of the block touch no thread row.
		if err := threads.EnsureConversation(ctx, conversationID, conversation); err != nil {
			return nil, err
		}
		upper, err := threads.ReserveSeqRange(ctx, conversationID, b.cfg.SegmentSize)
		if err != nil {
			return nil, err
		}
		observability.RecordSeqSegmentAlloc()
		first := upper - int64(b.cfg.SegmentSize) + 1
		return &seqReservation{
			first:   first,
			count:   count,
			advance: true,
			segment: true,
			next:    first + int64(count),
			high:    upper,
		}, nil
	}

	// Segments disabled (the default, byte-for-byte the old behaviour) ...
	if b.cfg.SegmentSize == 0 {
		lastSeq, err := threads.AllocateSeqRange(ctx, conversationID, conversation, count)
		if err != nil {
			return nil, err
		}
		// AllocateSeqRange already moved max_seq to lastSeq.
		return &seqReservation{first: lastSeq - int64(count) + 1, count: count}, nil
	}

	// ... or a batch larger than the configured block (defence): reserve exactly
	// this batch. It still only advances reserved_seq, and AdvanceMaxSeq after
	// the insert keeps max_seq equal to the written watermark.
	if err := threads.EnsureConversation(ctx, conversationID, conversation); err != nil {
		return nil, err
	}
	upper, err := threads.ReserveSeqRange(ctx, conversationID, count)
	if err != nil {
		return nil, err
	}
	return &seqReservation{first: upper - int64(count) + 1, count: count, advance: true}, nil
}

// highWatermark is the greatest seq this reservation makes visible to Postgres.
// For a segment block that is the block's reserved upper bound (later batches
// may consume the rest of it), otherwise the last seq of this batch.
func (r *seqReservation) highWatermark() int64 {
	if r == nil {
		return 0
	}
	if r.segment && r.high > 0 {
		return r.high
	}
	return r.first + int64(r.count) - 1
}

// reserveRedisSeq takes a range from Config.SeqAllocator and makes sure the
// conversation row exists, because the batch's AdvanceMaxSeq/UpdateAfterMessage
// need it. EnsureConversation runs first so a Redis failure cannot leave a
// half-created conversation behind; a rolled-back transaction rolls the row
// back with the rows, which only costs the (already consumed) Redis range.
func (b *Batcher) reserveRedisSeq(ctx context.Context, threads model.ConversationThreadsModel, conversationID string, conversation model.UpsertConversationParams, count int) (*seqReservation, error) {
	if err := threads.EnsureConversation(ctx, conversationID, conversation); err != nil {
		return nil, err
	}
	first, err := b.cfg.SeqAllocator.Allocate(ctx, conversationID, count)
	if err != nil {
		return nil, err
	}
	observability.RecordSeqAllocatorRedis()
	return &seqReservation{first: first, count: count, advance: true, redis: true}, nil
}

// installSeqReservation publishes a block after its transaction committed. A
// nil or fallback reservation is a no-op. The whole block may be exhausted by
// this batch, in which case nothing is kept for later batches.
func (b *Batcher) installSeqReservation(conversationID string, reservation *seqReservation) {
	if reservation == nil || !reservation.segment {
		return
	}
	b.segmentsMu.Lock()
	defer b.segmentsMu.Unlock()
	if b.segments == nil {
		b.segments = make(map[string]*seqSegment)
	}
	if reservation.next > reservation.high {
		delete(b.segments, conversationID)
		return
	}
	b.segments[conversationID] = &seqSegment{next: reservation.next, high: reservation.high}
}

// resolveDuplicates re-reads the batch's idempotency keys after a 23505: the keys
// that now exist are resolved (replay or conflict) and only the rest is retried.
func (b *Batcher) resolveDuplicates(pending []*request) ([]*request, error) {
	ctx, cancel := context.WithTimeout(context.Background(), b.cfg.TxTimeout)
	defer cancel()

	keys := make([]model.IdempotencyKey, len(pending))
	for i, req := range pending {
		keys[i] = model.IdempotencyKey{
			SenderID:    req.item.Row.SenderAccountId,
			ClientMsgID: req.item.Row.ClientMsgId,
		}
	}
	existing, err := b.messages.FindByIdempotencyKeys(ctx, keys)
	if err != nil {
		return nil, err
	}
	rest := make([]*request, 0, len(pending))
	for i, req := range pending {
		if row, ok := existing[keys[i]]; ok {
			applyExisting(req, row)
			continue
		}
		rest = append(rest, req)
	}
	return rest, nil
}

// applyExisting resolves a request whose idempotency key is already committed.
func applyExisting(req *request, row *model.Messages) {
	if row.PayloadHash != req.item.Row.PayloadHash {
		req.err = apperror.AlreadyExists("idempotency conflict")
		return
	}
	req.result = Result{Row: row, Deduplicated: true}
}

func failAll(batch []*request, err error) {
	for _, req := range batch {
		req.err = err
	}
}

// validateItem rejects a row that cannot be inserted (a programming error at the
// call site, returned rather than written).
func validateItem(item Item) error {
	row := item.Row
	switch {
	case row == nil:
		return errors.New("writebatch item requires a row")
	case row.MessageId == 0:
		return errors.New("writebatch item requires a message_id")
	case row.ConversationId == "":
		return errors.New("writebatch item requires a conversation_id")
	case row.SenderAccountId == "":
		return errors.New("writebatch item requires a sender_account_id")
	case row.ClientMsgId == "":
		return errors.New("writebatch item requires a client_msg_id")
	case row.PayloadHash == "":
		return errors.New("writebatch item requires a payload_hash")
	}
	return nil
}

// checkConversationConsistency guarantees the whole batch describes one
// conversation (single-chat user order is normalised by the model, so it is not
// compared).
func checkConversationConsistency(batch []*request) error {
	first := batch[0].item.Conversation
	for _, req := range batch[1:] {
		conversation := req.item.Conversation
		if conversation.ChatType != first.ChatType {
			return fmt.Errorf("writebatch batch mixes chat types %q and %q", first.ChatType, conversation.ChatType)
		}
		if conversation.GroupID != first.GroupID {
			return fmt.Errorf("writebatch batch mixes group ids %q and %q", first.GroupID, conversation.GroupID)
		}
	}
	return nil
}

// isRetryableTransactionError reports serialization failures and deadlocks, which
// are safe to retry as a whole batch (the transaction rolled back completely).
func isRetryableTransactionError(err error) bool {
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) {
		return false
	}
	return pgErr.Code == pgSerializationFailure || pgErr.Code == pgDeadlockDetected
}

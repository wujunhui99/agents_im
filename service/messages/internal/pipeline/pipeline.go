// Package pipeline is the messages domain's in-process async pipeline
// (target-architecture-v2 §5.2, extended by issue #704).
//
// It carries two independent lanes after the synchronous, durable write:
//
//	delivery lane — gateway fan-out (`message_received`). Best effort: a dropped
//	                event costs nothing but a client pull_messages.
//	state lane    — deferred user_conversation_states rows (visible/read) and the
//	                conversation_threads last-message projection (issue #704 P1).
//	                NOT best effort: a lost event leaves a user without a visible
//	                conversation, so it has its own capacity, its own workers, a
//	                per-conversation batch, bounded retries, and a synchronous
//	                inline fallback in the write path when it cannot be queued.
//
// Shape:
//   - one admission channel per lane, fixed capacity;
//   - one dispatcher per lane routing events to shards by
//     hash(conversation_id) % N, so every event of one conversation is handled by
//     the same worker (per-conversation ordering, cross-conversation parallelism);
//   - delivery workers push to the gateway; state workers coalesce consecutive
//     events of their shard into one database transaction (batch <= StateBatchSize).
//
// Backpressure is explicit, never silent: a full delivery admission queue
// (>= 90% of capacity) rejects the send with SERVICE_UNAVAILABLE BEFORE anything
// is written.
package pipeline

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"sync"
	"time"

	"github.com/zeromicro/go-zero/core/logx"

	"github.com/wujunhui99/agents_im/pkg/gateway/delivery"
	"github.com/wujunhui99/agents_im/pkg/observability"
)

const (
	// DefaultBuffer is the delivery admission channel capacity (target v2 §5.2).
	DefaultBuffer = 4096
	// DefaultWorkers is the number of delivery workers / conversation shards.
	DefaultWorkers = 8
	// DefaultEnqueueTimeout bounds how long a committed send waits for a free
	// delivery slot before its event is dropped (the message stays durable).
	DefaultEnqueueTimeout = 2 * time.Second
	// DefaultDrainTimeout bounds graceful shutdown draining.
	DefaultDrainTimeout = 10 * time.Second
	// BackpressurePercent is the delivery admission threshold (percent of capacity).
	BackpressurePercent = 90

	// DefaultStateBuffer is the deferred-state admission capacity. Two entries are
	// produced per send (state + delivery), so it is twice the delivery buffer.
	DefaultStateBuffer = 8192
	// DefaultStateWorkers is the number of state shards. Deliberately fewer than
	// the delivery workers: state work is pure database writes and wants larger
	// batches per transaction, not more concurrent commits on a 2 vCPU box.
	DefaultStateWorkers = 4
	// DefaultStateBatchSize is the maximum number of deferred-state events folded
	// into one transaction by a state worker. Raised 32 -> 64 (issue #704
	// state-fanout): after the per-conversation UPDATE fold a batch costs one
	// commit + one state INSERT chunk + C UPDATEs, so doubling the batch halves
	// the commit count for the same write volume. It is a config knob
	// (Pipeline.StateBatchSize / MESSAGES_PIPELINE_STATE_BATCH_SIZE), not a
	// constant callers depend on.
	DefaultStateBatchSize = 64
	// DefaultStateEnqueueTimeout bounds how long the write path waits for a free
	// state slot before falling back to applying the rows synchronously.
	DefaultStateEnqueueTimeout = 2 * time.Second
	// StateApplyAttempts is how many times one state batch is retried before it is
	// counted as failed (the rows are then missing for those users).
	StateApplyAttempts = 3
	// StateApplyTimeout bounds one ApplyBatch call.
	StateApplyTimeout = 5 * time.Second
	// deliveryBatchSize is how many consecutive delivery events a worker drains
	// before pushing them. One batch becomes exactly one BatchPushEvents RPC per
	// gateway instance (issue #704 P1), so this is also the RPC batch size.
	deliveryBatchSize = 16
	// deliveryPushAttempts is how many times one delivery batch is pushed before
	// it is counted as failed. Delivery is at-least-once: a retried batch may
	// duplicate a frame, and clients dedupe by server_msg_id.
	deliveryPushAttempts = 2
	// deliveryPushBackoff is the pause between two push attempts of one batch.
	deliveryPushBackoff = 20 * time.Millisecond
	// deliveryPushTimeout bounds one BatchPushEvents RPC.
	deliveryPushTimeout = 5 * time.Second
)

var (
	// ErrBackpressure means the delivery pipeline is saturated; the caller must
	// reject the request with SERVICE_UNAVAILABLE and must NOT write to the database.
	ErrBackpressure = errors.New("messages pipeline is saturated")
	// ErrEnqueueTimeout means the message was persisted but its delivery event
	// could not be queued in time; the caller returns success and the client
	// recovers through pull_messages.
	ErrEnqueueTimeout = errors.New("messages pipeline enqueue timed out")
	// ErrClosed means the pipeline is shutting down.
	ErrClosed = errors.New("messages pipeline is closed")
	// ErrStateDisabled means no StateApplier is configured; the caller must apply
	// the deferred rows synchronously (correctness first).
	ErrStateDisabled = errors.New("messages pipeline state lane is disabled")
	// ErrStateEnqueueTimeout means no state slot was free in time; the caller must
	// apply the deferred rows synchronously instead of dropping them.
	ErrStateEnqueueTimeout = errors.New("messages pipeline state enqueue timed out")
)

// Event is one persisted message bound for gateway delivery.
type Event struct {
	ConversationID string
	RecipientIDs   []string
	// Payload is the pre-marshalled gateway delivery event (delivery.Event JSON).
	Payload []byte
	// EventType is the delivery event type (delivery.EventMessageReceived);
	// empty defaults to that value on enqueue.
	EventType string
	// TraceID only feeds the gateway's logs/tracing (the payload already carries
	// the client-visible trace fields).
	TraceID string
	// ServerMsgID is kept for error logs only.
	ServerMsgID string
}

// StateEvent is one persisted message whose deferred state rows still have to be
// written: user_conversation_states (visible/read) and the conversation_threads
// last-message projection.
//
// Seq is the seq allocated synchronously by the write path; VisibleUserIDs is the
// participant set resolved before the write. Both are immutable, so applying the
// same event twice is a no-op (InsertStates/AdvanceReadSeq/UpdateAfterMessage are guarded).
type StateEvent struct {
	ConversationID string
	// ChatType is "single" or "group"; group conversations seed visible_start_seq
	// from the seq allocated before this message.
	ChatType       string
	SenderID       string
	VisibleUserIDs []string
	Seq            int64
	ServerMsgID    string
	SendTime       time.Time
}

// Validate rejects an event that cannot be applied (a programming error at the
// call site, returned rather than silently producing a half state row).
func (e StateEvent) Validate() error {
	switch {
	case e.ConversationID == "":
		return errors.New("state event requires conversation_id")
	case e.SenderID == "":
		return errors.New("state event requires sender_id")
	case e.ServerMsgID == "":
		return errors.New("state event requires server_msg_id")
	case e.Seq <= 0:
		return errors.New("state event requires a positive seq")
	}
	return nil
}

// Pusher delivers a batch of events to the gateway fan-out in one call. Concrete
// implementation: svc's gatewayclient adapter (one BatchPushEvents RPC per
// gateway instance for the whole slice).
type Pusher interface {
	PushBatch(ctx context.Context, events []Event) error
}

// StateApplier applies a batch of deferred state events atomically. The batch may
// span conversations; the implementation must be idempotent per event because a
// retried batch is re-applied from the start. It must not retain the slice.
type StateApplier interface {
	ApplyBatch(ctx context.Context, events []StateEvent) error
}

// Config configures a Pipeline. Zero values fall back to the defaults above.
type Config struct {
	Buffer         int
	Workers        int
	EnqueueTimeout time.Duration
	DrainTimeout   time.Duration

	StateBuffer         int
	StateWorkers        int
	StateBatchSize      int
	StateEnqueueTimeout time.Duration
}

func (c Config) withDefaults() Config {
	if c.Buffer <= 0 {
		c.Buffer = DefaultBuffer
	}
	if c.Workers <= 0 {
		c.Workers = DefaultWorkers
	}
	if c.Workers > c.Buffer {
		c.Workers = c.Buffer
	}
	if c.EnqueueTimeout <= 0 {
		c.EnqueueTimeout = DefaultEnqueueTimeout
	}
	if c.DrainTimeout <= 0 {
		c.DrainTimeout = DefaultDrainTimeout
	}
	if c.StateBuffer <= 0 {
		c.StateBuffer = DefaultStateBuffer
	}
	if c.StateWorkers <= 0 {
		c.StateWorkers = DefaultStateWorkers
	}
	if c.StateWorkers > c.StateBuffer {
		c.StateWorkers = c.StateBuffer
	}
	if c.StateBatchSize <= 0 {
		c.StateBatchSize = DefaultStateBatchSize
	}
	if c.StateEnqueueTimeout <= 0 {
		c.StateEnqueueTimeout = DefaultStateEnqueueTimeout
	}
	return c
}

// Pipeline is the process-internal async queue. It must be started once before
// serving traffic and closed on shutdown.
type Pipeline struct {
	cfg     Config
	pusher  Pusher
	applier StateApplier

	admission chan Event
	shards    []chan Event

	stateAdmission chan StateEvent
	stateShards    []chan StateEvent

	sendMu sync.RWMutex
	closed bool

	startOnce sync.Once
	closeOnce sync.Once

	workers sync.WaitGroup
}

// New validates dependencies and builds both lanes. Call Start to spawn workers.
// A nil applier disables the state lane: EnqueueState returns ErrStateDisabled and
// the write path applies those rows synchronously (still correct, just slower).
func New(cfg Config, pusher Pusher, applier StateApplier) (*Pipeline, error) {
	if pusher == nil {
		return nil, errors.New("messages pipeline requires a delivery pusher")
	}
	cfg = cfg.withDefaults()
	shardBuffer := cfg.Buffer / cfg.Workers
	if shardBuffer < 1 {
		shardBuffer = 1
	}
	stateShardBuffer := cfg.StateBuffer / cfg.StateWorkers
	if stateShardBuffer < 1 {
		stateShardBuffer = 1
	}
	p := &Pipeline{
		cfg:            cfg,
		pusher:         pusher,
		applier:        applier,
		admission:      make(chan Event, cfg.Buffer),
		shards:         make([]chan Event, cfg.Workers),
		stateAdmission: make(chan StateEvent, cfg.StateBuffer),
	}
	for i := range p.shards {
		p.shards[i] = make(chan Event, shardBuffer)
	}
	if applier != nil {
		p.stateShards = make([]chan StateEvent, cfg.StateWorkers)
		for i := range p.stateShards {
			p.stateShards[i] = make(chan StateEvent, stateShardBuffer)
		}
	}
	return p, nil
}

// Start spawns the dispatchers and the workers. It is idempotent.
func (p *Pipeline) Start() {
	p.startOnce.Do(func() {
		p.workers.Add(1)
		go p.dispatchDelivery()
		for i := range p.shards {
			p.workers.Add(1)
			go p.workDelivery(p.shards[i])
		}
		if p.applier != nil {
			p.workers.Add(1)
			go p.dispatchState()
			for i := range p.stateShards {
				p.workers.Add(1)
				go p.workState(p.stateShards[i])
			}
		}
	})
}

// Capacity returns the delivery admission channel capacity.
func (p *Pipeline) Capacity() int { return cap(p.admission) }

// Depth returns the current delivery admission queue length.
func (p *Pipeline) Depth() int { return len(p.admission) }

// StateDepth returns the current deferred-state admission queue length.
func (p *Pipeline) StateDepth() int { return len(p.stateAdmission) }

// CheckAdmission rejects the request when the delivery admission queue is at or
// above the backpressure threshold. Callers must run this BEFORE opening the write
// transaction: a saturated pipeline must not write to the database.
func (p *Pipeline) CheckAdmission() error {
	if len(p.admission)*100 >= cap(p.admission)*BackpressurePercent {
		return ErrBackpressure
	}
	return nil
}

// Enqueue hands a committed message's delivery event to the pipeline. It blocks
// for at most cfg.EnqueueTimeout. On ErrEnqueueTimeout / ErrClosed the message is
// already durable and the caller should return success (dropped metric is recorded
// here); ErrBackpressure is never returned after commit.
func (p *Pipeline) Enqueue(ctx context.Context, event Event) error {
	if event.ConversationID == "" {
		return errors.New("messages pipeline event requires conversation_id")
	}
	if len(event.Payload) == 0 {
		return errors.New("messages pipeline event requires a payload")
	}
	if event.EventType == "" {
		event.EventType = delivery.EventMessageReceived
	}

	p.sendMu.RLock()
	defer p.sendMu.RUnlock()
	if p.closed {
		observability.RecordPipelineDropped()
		return ErrClosed
	}

	timer := time.NewTimer(p.cfg.EnqueueTimeout)
	defer timer.Stop()
	select {
	case p.admission <- event:
		observability.RecordPipelineEnqueued()
		observability.SetPipelineDepth(len(p.admission))
		return nil
	case <-timer.C:
		observability.RecordPipelineDropped()
		observability.SetPipelineDepth(len(p.admission))
		return ErrEnqueueTimeout
	}
}

// EnqueueState hands the deferred state rows of a committed message to the state
// lane. Unlike Enqueue it never drops: the caller MUST apply the event
// synchronously when an error is returned (see send_message_logic).
func (p *Pipeline) EnqueueState(ctx context.Context, event StateEvent) error {
	if err := event.Validate(); err != nil {
		return err
	}
	if p.applier == nil {
		return ErrStateDisabled
	}

	p.sendMu.RLock()
	defer p.sendMu.RUnlock()
	if p.closed {
		return ErrClosed
	}

	timer := time.NewTimer(p.cfg.StateEnqueueTimeout)
	defer timer.Stop()
	select {
	case p.stateAdmission <- event:
		observability.SetStatePipelineDepth(len(p.stateAdmission))
		return nil
	case <-timer.C:
		observability.SetStatePipelineDepth(len(p.stateAdmission))
		return ErrStateEnqueueTimeout
	}
}

// Close stops admission, drains both lanes through the workers, and waits for the
// drain to finish or ctx to expire. It is safe to call more than once.
func (p *Pipeline) Close(ctx context.Context) error {
	p.closeOnce.Do(func() {
		p.sendMu.Lock()
		p.closed = true
		close(p.admission)
		if p.applier != nil {
			close(p.stateAdmission)
		}
		p.sendMu.Unlock()
	})

	done := make(chan struct{})
	go func() {
		p.workers.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("messages pipeline drain: %w", ctx.Err())
	}
}

// Shutdown is the graceful-stop entry point used by the service context: it
// bounds the drain by the configured DrainTimeout.
func (p *Pipeline) Shutdown() error {
	ctx, cancel := context.WithTimeout(context.Background(), p.cfg.DrainTimeout)
	defer cancel()
	if err := p.Close(ctx); err != nil {
		logx.Errorf("messages pipeline: undrained after %s (delivery=%d state=%d): %v",
			p.cfg.DrainTimeout, p.Depth(), p.StateDepth(), err)
		return err
	}
	return nil
}

// dispatchDelivery routes delivery events to their conversation shard, preserving
// per-conversation order (a single dispatcher + fixed shard per conversation).
func (p *Pipeline) dispatchDelivery() {
	defer p.workers.Done()
	for event := range p.admission {
		observability.SetPipelineDepth(len(p.admission))
		p.shards[shardIndex(event.ConversationID, len(p.shards))] <- event
	}
	for _, shard := range p.shards {
		close(shard)
	}
}

// dispatchState does the same for the state lane.
func (p *Pipeline) dispatchState() {
	defer p.workers.Done()
	for event := range p.stateAdmission {
		observability.SetStatePipelineDepth(len(p.stateAdmission))
		p.stateShards[shardIndex(event.ConversationID, len(p.stateShards))] <- event
	}
	// Drain finished: publish zero instead of leaving the last sampled depth.
	observability.SetStatePipelineDepth(0)
	for _, shard := range p.stateShards {
		close(shard)
	}
}

// workDelivery pushes one shard's events in FIFO order, draining up to
// deliveryBatchSize consecutive events per pass. Each pass is exactly one
// gateway push call carrying all of those events (issue #704 P1 批量推送), so the
// per-message RPC cost disappears instead of being merely amortised.
func (p *Pipeline) workDelivery(shard <-chan Event) {
	defer p.workers.Done()
	batch := make([]Event, 0, deliveryBatchSize)
	for {
		first, ok := <-shard
		if !ok {
			return
		}
		batch = append(batch[:0], first)
		more := true
		for more && len(batch) < deliveryBatchSize {
			select {
			case next, ok := <-shard:
				if !ok {
					p.deliverBatch(batch)
					return
				}
				batch = append(batch, next)
			default:
				more = false
			}
		}
		p.deliverBatch(batch)
	}
}

// deliverBatch pushes one batch with bounded retries. The whole batch is retried
// as a unit (at-least-once): a gateway that reverts mid-batch may see a few
// duplicate frames, which the client dedupes by server_msg_id.
func (p *Pipeline) deliverBatch(batch []Event) {
	if len(batch) == 0 {
		return
	}
	observability.ObservePushBatch(len(batch))

	var err error
	for attempt := 1; attempt <= deliveryPushAttempts; attempt++ {
		pushCtx, cancel := context.WithTimeout(context.Background(), deliveryPushTimeout)
		err = p.pusher.PushBatch(pushCtx, batch)
		cancel()
		if err == nil {
			break
		}
		if attempt < deliveryPushAttempts {
			logx.Errorf("messages pipeline: push batch of %d events attempt %d/%d failed, retrying in %s: %v",
				len(batch), attempt, deliveryPushAttempts, deliveryPushBackoff, err)
			time.Sleep(deliveryPushBackoff)
		}
	}
	if err != nil {
		for _, event := range batch {
			observability.RecordMessageDelivery("failed")
			logx.Errorf("messages pipeline: deliver server_msg_id=%s conversation_id=%s failed: %v",
				event.ServerMsgID, event.ConversationID, err)
		}
		return
	}
	for range batch {
		observability.RecordMessageDelivery("delivered")
	}
}

// workState coalesces one shard's events into batches and applies each batch in a
// single transaction.
func (p *Pipeline) workState(shard <-chan StateEvent) {
	defer p.workers.Done()
	batch := make([]StateEvent, 0, p.cfg.StateBatchSize)
	for {
		first, ok := <-shard
		if !ok {
			return
		}
		batch = append(batch[:0], first)
		more := true
		for more && len(batch) < p.cfg.StateBatchSize {
			select {
			case next, ok := <-shard:
				if !ok {
					p.applyStateBatch(batch)
					return
				}
				batch = append(batch, next)
			default:
				more = false
			}
		}
		p.applyStateBatch(batch)
	}
}

// applyStateBatch applies one batch with bounded retries. A batch that still fails
// is counted and logged with the affected messages: those users' state rows are
// missing until the read path repairs them, which is why the write path prefers a
// synchronous inline fallback over ever reaching this branch.
func (p *Pipeline) applyStateBatch(batch []StateEvent) {
	if len(batch) == 0 {
		return
	}
	var err error
	for attempt := 1; attempt <= StateApplyAttempts; attempt++ {
		attemptCtx, cancel := context.WithTimeout(context.Background(), StateApplyTimeout)
		err = p.applier.ApplyBatch(attemptCtx, batch)
		cancel()
		if err == nil {
			observability.RecordMessageStateApply("applied")
			return
		}
		if attempt < StateApplyAttempts {
			observability.RecordMessageStateApply("retried")
			backoff := time.Duration(attempt*attempt) * 10 * time.Millisecond
			logx.Errorf("messages pipeline: state batch attempt %d/%d failed (%d events), retrying in %s: %v",
				attempt, StateApplyAttempts, len(batch), backoff, err)
			time.Sleep(backoff)
		}
	}
	observability.RecordMessageStateApply("failed")
	logx.Errorf("messages pipeline: state batch of %d events failed after %d attempts (first conversation_id=%s seq=%d): %v",
		len(batch), StateApplyAttempts, batch[0].ConversationID, batch[0].Seq, err)
}

func shardIndex(conversationID string, shards int) int {
	hasher := fnv.New32a()
	_, _ = hasher.Write([]byte(conversationID))
	return int(hasher.Sum32() % uint32(shards))
}

// Package pipeline is the messages domain's in-process delivery pipeline
// (target-architecture-v2 §5.2). The write path persists synchronously first;
// after the transaction commits it hands a delivery event to this pipeline,
// which fans the event out to the gateway asynchronously.
//
// Shape:
//   - one admission channel (`chan deliveryEvent`) with a fixed capacity (4096);
//   - a single dispatcher that routes each event to one of N worker shards by
//     hash(conversation_id) % N — so all events of one conversation are handled
//     by the same worker and stay ordered, while different conversations run in
//     parallel;
//   - N workers (8) each calling the gateway BatchPushOneMsg surface.
//
// Backpressure is explicit, never silent: a full admission queue (>= 90% of
// capacity) rejects the send with SERVICE_UNAVAILABLE BEFORE anything is
// written. Once a message is durable, an enqueue that cannot complete within the
// timeout is counted as dropped (messages_pipeline_dropped_total) and the send
// still succeeds — clients reconcile through pull_messages.
package pipeline

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"sync"
	"time"

	"github.com/zeromicro/go-zero/core/logx"

	"github.com/wujunhui99/agents_im/pkg/observability"
)

const (
	// DefaultBuffer is the admission channel capacity (target v2 §5.2).
	DefaultBuffer = 4096
	// DefaultWorkers is the number of delivery workers / conversation shards.
	DefaultWorkers = 8
	// DefaultEnqueueTimeout bounds how long a committed send waits for a free
	// slot before its delivery event is dropped (the message stays durable).
	DefaultEnqueueTimeout = 2 * time.Second
	// DefaultDrainTimeout bounds graceful shutdown delivery draining.
	DefaultDrainTimeout = 10 * time.Second
	// BackpressurePercent is the admission threshold (percent of capacity).
	BackpressurePercent = 90
)

var (
	// ErrBackpressure means the pipeline is saturated; the caller must reject
	// the request with SERVICE_UNAVAILABLE and must NOT write to the database.
	ErrBackpressure = errors.New("messages pipeline is saturated")
	// ErrEnqueueTimeout means the message was persisted but its delivery event
	// could not be queued in time; the caller returns success and the client
	// recovers through pull_messages.
	ErrEnqueueTimeout = errors.New("messages pipeline enqueue timed out")
	// ErrClosed means the pipeline is shutting down.
	ErrClosed = errors.New("messages pipeline is closed")
)

// Event is one persisted message bound for gateway delivery.
type Event struct {
	ConversationID string
	RecipientIDs   []string
	// Payload is the pre-marshalled gateway delivery event (delivery.Event JSON).
	Payload []byte
	// ServerMsgID is kept for error logs only.
	ServerMsgID string
}

// Pusher delivers one event to the gateway fan-out. Concrete implementation:
// svc's gatewayclient adapter.
type Pusher interface {
	Push(ctx context.Context, conversationID string, recipientIDs []string, payload []byte) error
}

// Config configures a Pipeline. Zero values fall back to the defaults above.
type Config struct {
	Buffer         int
	Workers        int
	EnqueueTimeout time.Duration
	DrainTimeout   time.Duration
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
	return c
}

// Pipeline is the process-internal delivery queue. It must be started once
// before serving traffic and closed on shutdown.
type Pipeline struct {
	cfg    Config
	pusher Pusher

	admission chan Event
	shards    []chan Event

	sendMu sync.RWMutex
	closed bool

	startOnce sync.Once
	closeOnce sync.Once

	workers sync.WaitGroup
}

// New validates dependencies and builds the queue. Call Start to spawn workers.
func New(cfg Config, pusher Pusher) (*Pipeline, error) {
	if pusher == nil {
		return nil, errors.New("messages pipeline requires a delivery pusher")
	}
	cfg = cfg.withDefaults()
	shardBuffer := cfg.Buffer / cfg.Workers
	if shardBuffer < 1 {
		shardBuffer = 1
	}
	p := &Pipeline{
		cfg:       cfg,
		pusher:    pusher,
		admission: make(chan Event, cfg.Buffer),
		shards:    make([]chan Event, cfg.Workers),
	}
	for i := range p.shards {
		p.shards[i] = make(chan Event, shardBuffer)
	}
	return p, nil
}

// Start spawns the dispatcher and the delivery workers. It is idempotent.
func (p *Pipeline) Start() {
	p.startOnce.Do(func() {
		p.workers.Add(1)
		go p.dispatch()
		for i := range p.shards {
			p.workers.Add(1)
			go p.work(p.shards[i])
		}
	})
}

// Capacity returns the admission channel capacity.
func (p *Pipeline) Capacity() int { return cap(p.admission) }

// Depth returns the current admission queue length.
func (p *Pipeline) Depth() int { return len(p.admission) }

// CheckAdmission rejects the request when the admission queue is at or above the
// backpressure threshold. Callers must run this BEFORE opening the write
// transaction: a saturated pipeline must not write to the database.
func (p *Pipeline) CheckAdmission() error {
	if len(p.admission)*100 >= cap(p.admission)*BackpressurePercent {
		return ErrBackpressure
	}
	return nil
}

// Enqueue hands a committed message's delivery event to the pipeline. It blocks
// for at most cfg.EnqueueTimeout. On ErrEnqueueTimeout / ErrClosed the message
// is already durable and the caller should return success (dropped metric is
// recorded here); ErrBackpressure is never returned after commit.
func (p *Pipeline) Enqueue(ctx context.Context, event Event) error {
	if event.ConversationID == "" {
		return errors.New("messages pipeline event requires conversation_id")
	}
	if len(event.Payload) == 0 {
		return errors.New("messages pipeline event requires a payload")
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

// Close stops admission, drains queued events through the workers, and waits
// for the drain to finish or ctx to expire. It is safe to call more than once.
func (p *Pipeline) Close(ctx context.Context) error {
	p.closeOnce.Do(func() {
		p.sendMu.Lock()
		p.closed = true
		close(p.admission)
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
		logx.Errorf("messages pipeline: %d delivery events undrained after %s: %v", p.Depth(), p.cfg.DrainTimeout, err)
		return err
	}
	return nil
}

// dispatch routes admission events to their conversation shard, preserving
// per-conversation order (a single dispatcher + fixed shard per conversation).
func (p *Pipeline) dispatch() {
	defer p.workers.Done()
	for event := range p.admission {
		observability.SetPipelineDepth(len(p.admission))
		p.shards[shardIndex(event.ConversationID, len(p.shards))] <- event
	}
	for _, shard := range p.shards {
		close(shard)
	}
}

// work delivers one shard's events in FIFO order.
func (p *Pipeline) work(shard <-chan Event) {
	defer p.workers.Done()
	for event := range shard {
		p.deliver(event)
	}
}

func (p *Pipeline) deliver(event Event) {
	err := p.pusher.Push(context.Background(), event.ConversationID, event.RecipientIDs, event.Payload)
	if err != nil {
		observability.RecordMessageDelivery("failed")
		logx.Errorf("messages pipeline: deliver server_msg_id=%s conversation_id=%s failed: %v",
			event.ServerMsgID, event.ConversationID, err)
		return
	}
	observability.RecordMessageDelivery("delivered")
}

func shardIndex(conversationID string, shards int) int {
	hasher := fnv.New32a()
	_, _ = hasher.Write([]byte(conversationID))
	return int(hasher.Sum32() % uint32(shards))
}

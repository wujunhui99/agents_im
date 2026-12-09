package agent

import (
	"context"
	"log"
	"time"
)

// Poller drives the DB-polling inbox.
//
// Why polling instead of Kafka/WS: the runtime must not depend on consumer-group
// infrastructure for a UAT MVP, the messages table already has the
// (conversation_id, seq) index, and agent_runs.idempotency_key makes
// at-least-once polling safe. The trade-off is 0-2s latency and one query per
// interval; P1 replaces this with the existing message event stream.
type Poller struct {
	store          Store
	processor      *Processor
	interval       time.Duration
	batch          int
	enabled        bool
	autoAccept     bool
	friendAccepter FriendAccepter
	lastRecovery   time.Time
}

// FriendAccepter accepts incoming friend requests for the Agent. An internal
// Agent has no UI, so a user-initiated request is auto-accepted; agent-initiated
// requests still require the human to accept in the client.
type FriendAccepter interface {
	AcceptIncoming(ctx context.Context, agentID string) (int, error)
}

// PollerConfig configures the poller.
type PollerConfig struct {
	Interval       time.Duration
	Batch          int
	Enabled        bool
	AutoAccept     bool
	FriendAccepter FriendAccepter
}

// NewPoller builds a poller.
func NewPoller(store Store, processor *Processor, cfg PollerConfig) *Poller {
	interval := cfg.Interval
	if interval <= 0 {
		interval = 2 * time.Second
	}
	batch := cfg.Batch
	if batch <= 0 {
		batch = 8
	}
	return &Poller{
		store:          store,
		processor:      processor,
		interval:       interval,
		batch:          batch,
		enabled:        cfg.Enabled,
		autoAccept:     cfg.AutoAccept,
		friendAccepter: cfg.FriendAccepter,
	}
}

// Run polls until ctx is cancelled. Ticks are sequential, so a slow model call
// never overlaps itself.
func (p *Poller) Run(ctx context.Context) {
	if !p.enabled {
		log.Printf("agent-runtime: inbox poller disabled")
		<-ctx.Done()
		return
	}
	// Recover crash-abandoned runs once before the first poll.
	p.processor.RecoverStale(ctx)
	ticker := time.NewTicker(p.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			p.pollOnce(ctx)
		}
	}
}

func (p *Poller) pollOnce(ctx context.Context) {
	if ctx.Err() != nil {
		return
	}
	// Recover abandoned runs on a timer, not only when the inbox is empty: a
	// stuck pending/running run keeps its conversation in the pending list, so an
	// "only when idle" recovery would never fire.
	if time.Since(p.lastRecovery) >= time.Minute {
		p.processor.RecoverStale(ctx)
		p.lastRecovery = time.Now()
	}
	if p.autoAccept && p.friendAccepter != nil {
		if accepted, err := p.friendAccepter.AcceptIncoming(ctx, p.processor.AgentID()); err != nil {
			log.Printf("agent-runtime: auto-accept friend requests: %v", err)
		} else if accepted > 0 {
			log.Printf("agent-runtime: auto-accepted %d friend request(s)", accepted)
		}
	}
	pending, err := p.store.PendingConversations(ctx, p.processor.AgentID(), p.batch)
	if err != nil {
		log.Printf("agent-runtime: poll inbox: %v", err)
		return
	}
	for _, conversation := range pending {
		if ctx.Err() != nil {
			return
		}
		if err := p.processor.ProcessConversation(ctx, conversation); err != nil {
			log.Printf("agent-runtime: conversation %s: %v", conversation.ConversationID, err)
		}
	}
}

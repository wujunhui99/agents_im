package asyncwrite

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/zeromicro/go-zero/core/logx"

	"github.com/wujunhui99/agents_im/pkg/observability"
	domainerrors "github.com/wujunhui99/agents_im/service/messages/internal/domain/errors"
	"github.com/wujunhui99/agents_im/service/messages/internal/domain/model"
)

// maxClaimPages bounds one XAUTOCLAIM sweep so a huge PEL cannot starve new reads.
const maxClaimPages = 8

// PersistResult is the committed outcome of one conversation group.
type PersistResult struct {
	// Persisted is the number of fresh rows written.
	Persisted int
	// Deduplicated is the number of entries resolved by the idempotency key
	// (at-least-once redelivery: nothing new was written and nothing was pushed).
	Deduplicated int
}

// Persister commits one conversation's ordered messages and, after the commit,
// projects derived state and pushes fresh messages (the existing application
// command does exactly that in PersistBatch).
type Persister interface {
	PersistBatch(ctx context.Context, messages []*model.Message) (PersistResult, error)
}

// Consumer drains the sharded persist streams. One goroutine per shard means
// every conversation is persisted strictly in stream order by exactly one
// goroutine; different conversations proceed in parallel.
type Consumer struct {
	client    *redis.Client
	cfg       Config
	persister Persister

	mu      sync.Mutex
	started bool
	cancel  context.CancelFunc
	wg      sync.WaitGroup
}

// NewConsumer validates its dependencies. A nil client or persister is a startup
// error: the consumer is the only writer when the async mode is on.
func NewConsumer(client *redis.Client, cfg Config, persister Persister) (*Consumer, error) {
	if client == nil {
		return nil, errors.New("async write consumer requires a redis client")
	}
	if persister == nil {
		return nil, errors.New("async write consumer requires a persister")
	}
	cfg = cfg.withDefaults()
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return &Consumer{client: client, cfg: cfg, persister: persister}, nil
}

// Start creates the consumer group on every shard stream and starts one reader
// goroutine per shard plus the lag/pending reporter. It is safe to call once;
// a second call is a no-op. The group starts at "0" on first creation so any
// entry already in a stream is replayed (persistence is idempotent) rather than
// skipped.
func (c *Consumer) Start(ctx context.Context) error {
	c.mu.Lock()
	if c.started {
		c.mu.Unlock()
		return nil
	}
	c.started = true
	runCtx, cancel := context.WithCancel(ctx)
	c.cancel = cancel
	c.mu.Unlock()

	for shard := 0; shard < c.cfg.Shards; shard++ {
		if err := ensureGroup(runCtx, c.client, StreamKey(shard), c.cfg.Group); err != nil {
			cancel()
			return fmt.Errorf("async write: create consumer group for %s: %w", StreamKey(shard), err)
		}
	}
	for shard := 0; shard < c.cfg.Shards; shard++ {
		c.wg.Add(1)
		go c.runShard(runCtx, shard)
	}
	c.wg.Add(1)
	go c.reportMetrics(runCtx)
	return nil
}

// Close stops the readers and waits (bounded by DrainTimeout) for in-flight
// groups to finish. Unprocessed entries stay in the group's PEL, so the next
// start (or another replica) reclaims them with XAUTOCLAIM.
func (c *Consumer) Close() error {
	c.mu.Lock()
	cancel := c.cancel
	c.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	done := make(chan struct{})
	go func() {
		c.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-time.After(c.cfg.DrainTimeout):
		return fmt.Errorf("async write consumer: in-flight batch did not drain within %s", c.cfg.DrainTimeout)
	}
}

// ensureGroup creates the group (and the stream) if missing; BUSYGROUP is the
// normal "group already exists" answer and is not an error.
func ensureGroup(ctx context.Context, client *redis.Client, stream, group string) error {
	err := client.XGroupCreateMkStream(ctx, stream, group, "0").Err()
	if err == nil || strings.Contains(err.Error(), "BUSYGROUP") {
		return nil
	}
	return err
}

// runShard is the per-shard loop: blocking read of new entries, then a bounded
// pending-entry sweep. Both paths go through handleEntries, so reclaimed entries
// are persisted and acked exactly like new ones.
func (c *Consumer) runShard(ctx context.Context, shard int) {
	defer c.wg.Done()
	stream := StreamKey(shard)
	lastClaim := time.Time{}
	for {
		if ctx.Err() != nil {
			return
		}
		read, err := c.client.XReadGroup(ctx, &redis.XReadGroupArgs{
			Group:    c.cfg.Group,
			Consumer: c.cfg.consumerName(shard),
			Streams:  []string{stream, ">"},
			Count:    int64(c.cfg.BatchSize),
			Block:    c.cfg.ReadBlock,
		}).Result()
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			if !errors.Is(err, redis.Nil) {
				// redis.Nil is the normal empty block timeout, not a failure.
				logx.Errorf("async write: read %s failed: %v", stream, err)
				if !sleepContext(ctx, c.cfg.RetryBackoff) {
					return
				}
				continue
			}
		}
		for _, result := range read {
			c.handleEntries(ctx, stream, result.Messages)
		}
		if c.claimDue(lastClaim) {
			c.reclaim(ctx, shard)
			lastClaim = time.Now()
		}
	}
}

// claimDue keeps XAUTOCLAIM frequency proportional to the configured idle
// threshold: a 30s claim window does not need a sweep every read timeout, while
// tests with a ~0 threshold sweep on every pass.
func (c *Consumer) claimDue(last time.Time) bool {
	interval := c.cfg.ClaimMinIdle
	if interval > 15*time.Second {
		interval = 15 * time.Second
	}
	if interval < time.Second {
		return true
	}
	return time.Since(last) >= interval
}

// handleEntries decodes one read batch, groups it by conversation (first
// appearance order preserved) and persists each group. A group that fails is
// left in the PEL for XAUTOCLAIM; a group that succeeds is XACKed. Entries that
// cannot be decoded are poison: they are acked and counted as failed, otherwise
// one bad entry would block its shard forever.
func (c *Consumer) handleEntries(ctx context.Context, stream string, entries []redis.XMessage) {
	if len(entries) == 0 {
		return
	}
	type conversationGroup struct {
		messages []*model.Message
		entryIDs []string
	}
	groups := make([]*conversationGroup, 0, len(entries))
	index := make(map[string]int, len(entries))

	for _, entry := range entries {
		message, err := decodeMessage(entry)
		if err != nil {
			observability.RecordAsyncWriteFailed(1)
			logx.Errorf("async write: dropping undecodable stream entry %s from %s: %v", entry.ID, stream, err)
			c.ack(ctx, stream, []string{entry.ID})
			continue
		}
		conversationID := message.ConversationID.String()
		position, ok := index[conversationID]
		if !ok {
			position = len(groups)
			index[conversationID] = position
			groups = append(groups, &conversationGroup{})
		}
		groups[position].messages = append(groups[position].messages, message)
		groups[position].entryIDs = append(groups[position].entryIDs, entry.ID)
	}

	for _, group := range groups {
		if ctx.Err() != nil {
			// Shutdown: leave the remaining groups in the PEL for the next run.
			return
		}
		result, err := c.persistGroup(ctx, group.messages)
		if err != nil {
			observability.RecordAsyncWriteFailed(len(group.messages))
			if permanentPersistError(err) {
				// A replay can never fix this group (same key, different payload, or
				// an invalid row): ack it so it stops blocking the shard's PEL.
				logx.Errorf(
					"async write: dropping conversation_id=%q (%d messages) after a permanent persistence failure: %v",
					group.messages[0].ConversationID.String(), len(group.messages), err)
				c.ack(ctx, stream, group.entryIDs)
				continue
			}
			logx.Errorf(
				"async write: persist conversation_id=%q (%d messages) failed, leaving entries pending for XAUTOCLAIM: %v",
				group.messages[0].ConversationID.String(), len(group.messages), err)
			continue
		}
		observability.RecordAsyncWritePersisted(result.Persisted)
		observability.RecordAsyncWriteDeduplicated(result.Deduplicated)
		c.ack(ctx, stream, group.entryIDs)
	}
}

// persistGroup retries one conversation group immediately a few times; after
// that the entries stay pending (the group is retried by XAUTOCLAIM). The
// transaction itself is idempotent, so a retry after an unknown commit outcome
// is safe.
func (c *Consumer) persistGroup(ctx context.Context, messages []*model.Message) (PersistResult, error) {
	var lastErr error
	for attempt := 1; attempt <= c.cfg.RetryAttempts; attempt++ {
		// Values (trace context) survive, cancellation does not: a shutdown must
		// not abort a transaction that may be about to commit. The store has its
		// own bounded transaction context.
		attemptCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), c.cfg.PersistTimeout)
		result, err := c.persister.PersistBatch(attemptCtx, messages)
		cancel()
		if err == nil {
			return result, nil
		}
		lastErr = err
		if attempt < c.cfg.RetryAttempts {
			logx.Errorf("async write: persist attempt %d/%d failed (%d messages): %v",
				attempt, c.cfg.RetryAttempts, len(messages), err)
			if !sleepContext(ctx, c.cfg.RetryBackoff*time.Duration(attempt)) {
				return PersistResult{}, lastErr
			}
		}
	}
	return PersistResult{}, lastErr
}

// ack acknowledges entries after their group committed AND deletes them from the
// stream. XACK alone would leave them in the stream forever (XLEN only grows), so
// the producer's MaxLen backpressure would eventually reject every message even
// though nothing is pending. XDEL runs in the same pipeline right after XACK;
// an error leaves the entries for XAUTOCLAIM (already-persisted entries are
// resolved by the idempotency key, so a redelivery is harmless).
func (c *Consumer) ack(ctx context.Context, stream string, entryIDs []string) {
	if len(entryIDs) == 0 {
		return
	}
	ackCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), DefaultAckTimeout)
	defer cancel()
	pipe := c.client.Pipeline()
	pipe.XAck(ackCtx, stream, c.cfg.Group, entryIDs...)
	pipe.XDel(ackCtx, stream, entryIDs...)
	if _, err := pipe.Exec(ackCtx); err != nil {
		logx.Errorf("async write: XACK/XDEL %d entries of %s failed, they will be reclaimed: %v", len(entryIDs), stream, err)
	}
}

// reclaim sweeps the consumer group's PEL for entries idle longer than
// ClaimMinIdle (a crashed consumer's backlog) and processes them through the
// normal path. Only one consumer goroutine per shard calls it, so the sweep
// cannot race this process's own reads.
func (c *Consumer) reclaim(ctx context.Context, shard int) {
	stream := StreamKey(shard)
	start := "0-0"
	for page := 0; page < maxClaimPages; page++ {
		if ctx.Err() != nil {
			return
		}
		// go-redis sends min-idle-time in milliseconds.
		messages, next, err := c.client.XAutoClaim(ctx, &redis.XAutoClaimArgs{
			Stream:   stream,
			Group:    c.cfg.Group,
			Consumer: c.cfg.consumerName(shard),
			MinIdle:  c.cfg.ClaimMinIdle,
			Start:    start,
			Count:    int64(c.cfg.BatchSize),
		}).Result()
		if err != nil {
			if ctx.Err() == nil {
				logx.Errorf("async write: XAUTOCLAIM %s failed: %v", stream, err)
			}
			return
		}
		if len(messages) > 0 {
			c.handleEntries(ctx, stream, messages)
		}
		if next == "" || next == "0-0" || next == start {
			return
		}
		start = next
	}
}

// reportMetrics refreshes the lag and pending gauges. Lag is the sum of the
// consumer group's XINFO GROUPS lag (entries appended but not yet delivered to
// the group, Redis 7); when a server cannot compute it (-1, e.g. miniredis or an
// old Redis) the shard's XLEN is used as the documented approximation. Pending is
// the group's PEL size — the signal of a stuck or retrying consumer.
func (c *Consumer) reportMetrics(ctx context.Context) {
	defer c.wg.Done()
	ticker := time.NewTicker(c.cfg.MetricsInterval)
	defer ticker.Stop()
	for {
		c.refreshMetrics(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (c *Consumer) refreshMetrics(ctx context.Context) {
	metricsCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	var lag, pending int64
	for shard := 0; shard < c.cfg.Shards; shard++ {
		stream := StreamKey(shard)
		found := false
		groups, err := c.client.XInfoGroups(metricsCtx, stream).Result()
		if err == nil {
			for _, group := range groups {
				if group.Name != c.cfg.Group {
					continue
				}
				found = true
				if group.Lag >= 0 {
					lag += group.Lag
				} else if length, lengthErr := c.client.XLen(metricsCtx, stream).Result(); lengthErr == nil {
					lag += length
				}
				pending += group.Pending
			}
		}
		if !found {
			if length, lengthErr := c.client.XLen(metricsCtx, stream).Result(); lengthErr == nil {
				lag += length
			}
		}
	}
	observability.SetAsyncWriteLag(lag)
	observability.SetAsyncWritePending(pending)
}

// sleepContext waits for d or until ctx is cancelled; it reports whether the
// wait completed (false means the context was cancelled).
func sleepContext(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

// permanentPersistError reports failures that replaying the same entry cannot
// fix. Such entries are acked (and counted as failed) instead of staying in the
// PEL forever; a transport/database failure is retryable and stays pending.
func permanentPersistError(err error) bool {
	switch domainerrors.CodeOf(err) {
	case domainerrors.CodeAlreadyExists, domainerrors.CodeInvalidArgument,
		domainerrors.CodeForbidden, domainerrors.CodeNotFound:
		return true
	default:
		return false
	}
}

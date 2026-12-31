// Package asyncwrite implements the optional Redis-Stream write path for the
// messages context (issue #704).
//
// With MESSAGES_ASYNC_WRITE=redis-stream the gRPC adapter's write path stops
// persisting synchronously:
//
//	SendMessage: validate/authorise → XADD to a sharded stream → ACK with the
//	             producer-generated server_msg_id, send_time and seq 0
//
// A persist consumer (one goroutine per shard, so every conversation is handled
// by exactly one goroutine) reads batches from the stream, groups them by
// conversation, commits each group through the existing writebatch path
// (one seq range + one multi-row insert + the (sender_id, client_msg_id)
// idempotency key), XACKs the entries, and only then runs the existing state
// lane and delivery lane with the REAL seq.
//
// The mode is off by default (Mode == ""): the synchronous path is untouched and
// byte-for-byte unchanged. See docs/qa/msg-write-optimization.md §27 for the
// ACK contract, the hole/loss windows and the rollback procedure.
package asyncwrite

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash/fnv"
	"strings"
	"time"

	domainerrors "github.com/wujunhui99/agents_im/service/messages/internal/domain/errors"
)

const (
	// ModeDisabled keeps the synchronous write path (default).
	ModeDisabled = ""
	// ModeRedisStream enables the sharded Redis-Stream async write path.
	ModeRedisStream = "redis-stream"

	// DefaultShards is the number of persist streams. A conversation is routed
	// to one shard by hash(conversation_id), which is what gives per-conversation
	// ordering (one consumer goroutine per shard).
	DefaultShards = 16
	// DefaultBatchSize is the maximum number of stream entries one XREADGROUP
	// returns, and therefore the maximum number of messages folded into one
	// consumer pass.
	DefaultBatchSize = 128
	// DefaultMaxLen is the per-stream backlog threshold. A produce whose shard is
	// at or above it is rejected with SERVICE_UNAVAILABLE (503) instead of being
	// silently dropped or trimmed.
	DefaultMaxLen = 100000
	// DefaultGroup is the consumer group name shared by every replica.
	DefaultGroup = "msg-persist"
	// DefaultClaimMinIdle is how long an entry may stay in another consumer's
	// PEL before XAUTOCLAIM takes it over (a crashed consumer's backlog).
	DefaultClaimMinIdle = 30 * time.Second
	// DefaultReadBlock bounds one XREADGROUP blocking read; it is also the loop's
	// cancellation granularity.
	DefaultReadBlock = time.Second
	// DefaultDedupeTTL keeps the producer-side (sender_id, client_msg_id) →
	// server_msg_id mapping. It only serves the ACK consistency of retries; the
	// consumer's database idempotency key is the real duplicate guard, so losing
	// this key (AOF window) is harmless beyond a stale server_msg_id in the retry
	// ACK.
	DefaultDedupeTTL = 24 * time.Hour
	// DefaultRetryAttempts bounds the immediate retries of one conversation group
	// before its entries are left in the PEL for XAUTOCLAIM.
	DefaultRetryAttempts = 3
	// DefaultRetryBackoff is the pause between immediate group retries.
	DefaultRetryBackoff = 50 * time.Millisecond
	// DefaultPersistTimeout bounds one PersistBatch attempt (a background context
	// with the caller's values; shutdown must not abort a committing transaction).
	DefaultPersistTimeout = 30 * time.Second
	// DefaultAckTimeout bounds one XACK.
	DefaultAckTimeout = 5 * time.Second
	// DefaultDrainTimeout bounds graceful consumer shutdown.
	DefaultDrainTimeout = 20 * time.Second
	// DefaultMetricsInterval is how often the lag/pending gauges are refreshed.
	DefaultMetricsInterval = 5 * time.Second

	streamKeyPrefix = "msg.persist."
	dedupeKeyPrefix = "msg.persist.dedupe."
)

// ErrBacklog is returned (as a domain Unavailable error, mapped to 503) when the
// target shard's stream is at or above MaxLen. The message is NOT enqueued.
var ErrBacklog = domainerrors.Unavailable("message backlog is full, retry later")

// Config configures the async write path. Zero values fall back to the defaults.
type Config struct {
	// Shards is the number of persist streams (16 by default).
	Shards int
	// BatchSize is the XREADGROUP COUNT / per-pass message cap (128 by default).
	BatchSize int
	// MaxLen is the per-stream backlog threshold; at or above it produce fails
	// with 503 (100000 by default). The stream is never MAXLEN-trimmed (that would
	// silently lose accepted-but-unpersisted entries); acknowledged entries are
	// XDELed by the consumer, so XLEN is the real backlog.
	MaxLen int
	// Group is the Redis consumer group name (msg-persist by default).
	Group string
	// ConsumerName is the consumer-name prefix; the shard index is appended. The
	// service sets it to a stable per-process identity (pod name) so a restarted
	// process claims its predecessor's PEL entries instead of consuming them
	// concurrently.
	ConsumerName string
	// ClaimMinIdle is the XAUTOCLAIM min-idle threshold.
	ClaimMinIdle time.Duration
	// ReadBlock bounds one blocking XREADGROUP.
	ReadBlock time.Duration
	// DedupeTTL is the producer-side retry dedupe TTL.
	DedupeTTL time.Duration
	// RetryAttempts / RetryBackoff bound the immediate retries of one group.
	RetryAttempts int
	RetryBackoff  time.Duration
	// PersistTimeout bounds one group persistence attempt.
	PersistTimeout time.Duration
	// DrainTimeout bounds consumer shutdown.
	DrainTimeout time.Duration
	// MetricsInterval is the lag/pending refresh period.
	MetricsInterval time.Duration
}

func (c Config) withDefaults() Config {
	if c.Shards <= 0 {
		c.Shards = DefaultShards
	}
	if c.BatchSize <= 0 {
		c.BatchSize = DefaultBatchSize
	}
	if c.MaxLen <= 0 {
		c.MaxLen = DefaultMaxLen
	}
	if strings.TrimSpace(c.Group) == "" {
		c.Group = DefaultGroup
	}
	if strings.TrimSpace(c.ConsumerName) == "" {
		c.ConsumerName = "messages"
	}
	if c.ClaimMinIdle <= 0 {
		c.ClaimMinIdle = DefaultClaimMinIdle
	}
	if c.ReadBlock <= 0 {
		c.ReadBlock = DefaultReadBlock
	}
	if c.DedupeTTL <= 0 {
		c.DedupeTTL = DefaultDedupeTTL
	}
	if c.RetryAttempts <= 0 {
		c.RetryAttempts = DefaultRetryAttempts
	}
	if c.RetryBackoff <= 0 {
		c.RetryBackoff = DefaultRetryBackoff
	}
	if c.PersistTimeout <= 0 {
		c.PersistTimeout = DefaultPersistTimeout
	}
	if c.DrainTimeout <= 0 {
		c.DrainTimeout = DefaultDrainTimeout
	}
	if c.MetricsInterval <= 0 {
		c.MetricsInterval = DefaultMetricsInterval
	}
	return c
}

// Validate rejects a configuration that cannot work (a startup failure is better
// than an async path that quietly rejects every message).
func (c Config) Validate() error {
	if c.Shards <= 0 {
		return errors.New("async write shards must be positive")
	}
	if c.BatchSize <= 0 {
		return errors.New("async write batch size must be positive")
	}
	if c.MaxLen <= 0 {
		return errors.New("async write max stream length must be positive")
	}
	if c.BatchSize > c.MaxLen {
		return fmt.Errorf("async write batch size %d must not exceed max stream length %d", c.BatchSize, c.MaxLen)
	}
	if strings.TrimSpace(c.Group) == "" {
		return errors.New("async write consumer group is required")
	}
	if c.DedupeTTL < time.Second {
		return errors.New("async write dedupe ttl must be at least 1s")
	}
	return nil
}

// ParseMode normalises the async write mode and rejects unknown values, so a
// typo fails at startup instead of silently falling back to a different path.
func ParseMode(raw string) (string, error) {
	switch mode := strings.ToLower(strings.TrimSpace(raw)); mode {
	case ModeDisabled:
		return ModeDisabled, nil
	case ModeRedisStream:
		return ModeRedisStream, nil
	default:
		return "", fmt.Errorf("invalid async write mode %q: must be empty (synchronous) or %q", raw, ModeRedisStream)
	}
}

// Enabled reports whether the redis-stream write path is selected.
func Enabled(mode string) bool { return mode == ModeRedisStream }

// StreamKey returns the Redis key of one shard's persist stream.
func StreamKey(shard int) string { return fmt.Sprintf("%s%d", streamKeyPrefix, shard) }

// ShardFor routes a conversation to its stream shard. Hashing the conversation
// id (not the message id) is what keeps one conversation's entries on one shard
// and therefore in one consumer goroutine. FNV-1a matches the in-process
// pipeline's shard function.
func ShardFor(conversationID string, shards int) int {
	if shards <= 0 {
		shards = DefaultShards
	}
	hasher := fnv.New32a()
	_, _ = hasher.Write([]byte(conversationID))
	return int(hasher.Sum32() % uint32(shards))
}

// DedupeKey is the producer-side retry key for one idempotency key. It uses a
// truncated SHA-256 rather than a short non-cryptographic hash: a hash collision
// here would silently treat a different message as a retry (wrong ACK id, no
// enqueue), so the key must be collision-resistant as well as separator-safe.
func DedupeKey(senderID, clientMsgID string) string {
	sum := sha256.Sum256([]byte(senderID + "\x00" + clientMsgID))
	return dedupeKeyPrefix + hex.EncodeToString(sum[:16])
}

// SnapshotKey stores the first enqueue's payload next to its dedupe key, so a
// retry can replay the original ACK byte-for-byte (MCP e2e B2). It shares the
// dedupe key's TTL and is written in the same atomic script.
func SnapshotKey(senderID, clientMsgID string) string {
	return DedupeKey(senderID, clientMsgID) + ":snapshot"
}

func (c Config) consumerName(shard int) string {
	return fmt.Sprintf("%s-%d", c.ConsumerName, shard)
}

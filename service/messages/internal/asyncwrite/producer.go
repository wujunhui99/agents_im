package asyncwrite

import (
	"context"
	"errors"

	"strconv"

	"github.com/redis/go-redis/v9"
	"github.com/zeromicro/go-zero/core/logx"

	"github.com/wujunhui99/agents_im/pkg/observability"
	"github.com/wujunhui99/agents_im/service/messages/internal/application/port"
	domainerrors "github.com/wujunhui99/agents_im/service/messages/internal/domain/errors"
	"github.com/wujunhui99/agents_im/service/messages/internal/domain/model"
)

// enqueueScript does the whole produce step in ONE Redis round trip, atomically:
//
//  1. a replay of the same (sender_id, client_msg_id) returns the original
//     server_msg_id and enqueues nothing (keeps the seq-less ACK stable across a
//     client retry); a replay with a different payload hash is an idempotency
//     conflict, exactly like the synchronous store's unique key;
//  2. a shard at or above MaxLen returns "full" and nothing is enqueued (the
//     caller rejects with SERVICE_UNAVAILABLE);
//  3. otherwise XADD appends the message and the retry mapping is stored with
//     the configured TTL.
//
// KEYS[1] = shard stream, KEYS[2] = retry dedupe key, KEYS[3] = original ACK
// snapshot key.
// ARGV[1] = max length, ARGV[2] = server_msg_id, ARGV[3] = payload,
// ARGV[4] = conversation_id, ARGV[5] = client_msg_id, ARGV[6] = dedupe TTL (s),
// ARGV[7] = payload hash, ARGV[8] = public id. The dedupe value is
// "<server_msg_id>|<payload_hash>|<public_id>"; the snapshot key holds the
// original payload, so a retry can answer with the FIRST ACK (send_time,
// created_at, content) instead of the retry instant (MCP e2e B2).
var enqueueScript = redis.NewScript(`
local existing = redis.call('GET', KEYS[2])
if existing then
  local sep = string.find(existing, '|', 1, true)
  local existing_id = string.sub(existing, 1, sep - 1)
  local rest = string.sub(existing, sep + 1)
  local sep2 = string.find(rest, '|', 1, true)
  local existing_hash = string.sub(rest, 1, sep2 - 1)
  local existing_public = string.sub(rest, sep2 + 1)
  local snapshot = redis.call('GET', KEYS[3]) or ''
  if existing_hash ~= ARGV[7] then
    return {3, existing_id, existing_public, snapshot}
  end
  return {1, existing_id, existing_public, snapshot}
end
local length = redis.call('XLEN', KEYS[1])
if length >= tonumber(ARGV[1]) then
  return {2, tostring(length)}
end
redis.call('XADD', KEYS[1], '*',
  'server_msg_id', ARGV[2],
  'conversation_id', ARGV[4],
  'client_msg_id', ARGV[5],
  'payload', ARGV[3])
redis.call('SET', KEYS[2], ARGV[2] .. '|' .. ARGV[7] .. '|' .. ARGV[8], 'EX', tonumber(ARGV[6]))
redis.call('SET', KEYS[3], ARGV[3], 'EX', tonumber(ARGV[6]))
return {0, ARGV[2], ARGV[8], ARGV[3]}
`)

// Producer implements port.AsyncWriter on top of the sharded Redis Streams.
// It is safe for concurrent use.
type Producer struct {
	client *redis.Client
	cfg    Config
}

// NewProducer validates its dependencies and configuration; a nil client or an
// invalid shard/batch configuration is a startup error, never a silent fallback.
func NewProducer(client *redis.Client, cfg Config) (*Producer, error) {
	if client == nil {
		return nil, errors.New("async write producer requires a redis client")
	}
	cfg = cfg.withDefaults()
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return &Producer{client: client, cfg: cfg}, nil
}

// Enqueue validates, encodes and XADDs one already domain-validated message. A
// replayed idempotency key is not enqueued again; its result carries the original
// server message id so the ACK stays stable.
//
// The ACK the caller builds from the message is seq-less by design: the real seq
// is assigned later by the consumer, in the producer's conversation order.
func (p *Producer) Enqueue(ctx context.Context, message *model.Message) (port.AsyncEnqueueResult, error) {
	if message == nil {
		return port.AsyncEnqueueResult{}, domainerrors.InvalidArgument("message is required")
	}
	payload, err := encodeMessage(message)
	if err != nil {
		return port.AsyncEnqueueResult{}, domainerrors.InternalWithCause(err)
	}
	shard := ShardFor(message.ConversationID.String(), p.cfg.Shards)
	keys := []string{
		StreamKey(shard),
		DedupeKey(message.SenderID, message.ClientMsgID),
		SnapshotKey(message.SenderID, message.ClientMsgID),
	}
	result, err := enqueueScript.Run(ctx, p.client, keys,
		p.cfg.MaxLen,
		message.ID.String(),
		string(payload),
		message.ConversationID.String(),
		message.ClientMsgID,
		int64(p.cfg.DedupeTTL.Seconds()),
		message.PayloadHash,
		message.PublicID,
	).Result()
	if err != nil {
		// Redis is required for this mode: surface it as 503 so the client
		// retries instead of treating the message as permanently rejected.
		observability.RecordAsyncWriteFailed(1)
		logx.WithContext(ctx).Errorf(
			"async write: enqueue failed server_msg_id=%d conversation_id=%q: %v",
			message.ID.Int64(), message.ConversationID.String(), err)
		return port.AsyncEnqueueResult{}, domainerrors.Unavailable("message queue is unavailable, retry later")
	}
	values, ok := result.([]any)
	if !ok || len(values) < 2 {
		return port.AsyncEnqueueResult{}, domainerrors.Internal("message queue returned an unexpected enqueue result")
	}
	code, ok := values[0].(int64)
	if !ok {
		return port.AsyncEnqueueResult{}, domainerrors.Internal("message queue returned a malformed enqueue result")
	}
	switch code {
	case 0:
		observability.RecordAsyncWriteEnqueued()
		return port.AsyncEnqueueResult{ServerMsgID: message.ID, PublicID: message.PublicID}, nil
	case 1:
		// Idempotent replay: the original ACK's server_msg_id is still valid and
		// the message is already queued or persisted. Do not enqueue a second copy.
		existingID, parseErr := strconv.ParseInt(stringValueOrEmpty(values[1]), 10, 64)
		if parseErr != nil || existingID <= 0 {
			return port.AsyncEnqueueResult{}, domainerrors.Internal("message queue returned a malformed dedupe result")
		}
		result := port.AsyncEnqueueResult{
			Deduplicated: true,
			ServerMsgID:  model.MessageID(existingID),
			PublicID:     stringValueOrEmpty(valuesAt(values, 2)),
		}
		// The original ACK snapshot makes the retry answer the first response,
		// not the retry instant. An empty snapshot is a dedupe entry written by
		// a pre-upgrade producer; the caller falls back to id/public only.
		if snapshot := stringValueOrEmpty(valuesAt(values, 3)); snapshot != "" {
			original, decodeErr := decodeMessagePayload(snapshot, strconv.FormatInt(existingID, 10))
			if decodeErr != nil {
				logx.WithContext(ctx).Errorf(
					"async write: dedupe snapshot is malformed server_msg_id=%d: %v", existingID, decodeErr)
				return port.AsyncEnqueueResult{}, domainerrors.Internal("message queue returned a malformed dedupe snapshot")
			}
			result.Snapshot = original
		}
		return result, nil
	case 2:
		logx.WithContext(ctx).Errorf(
			"async write: shard %d backlog at/over threshold %d, rejected conversation_id=%q",
			shard, p.cfg.MaxLen, message.ConversationID.String())
		return port.AsyncEnqueueResult{}, ErrBacklog
	case 3:
		return port.AsyncEnqueueResult{}, domainerrors.ErrIdempotentConflict
	default:
		return port.AsyncEnqueueResult{}, domainerrors.Internal("message queue returned an unknown enqueue result")
	}
}

// Config returns the effective configuration (defaults applied). The service
// uses it for logging/startup visibility.
func (p *Producer) Config() Config { return p.cfg }

// stringValueOrEmpty renders a Lua return value for parsing.
func valuesAt(values []any, index int) any {
	if index < 0 || index >= len(values) {
		return nil
	}
	return values[index]
}

func stringValueOrEmpty(value any) string {
	switch typed := value.(type) {
	case string:
		return typed
	case []byte:
		return string(typed)
	default:
		return ""
	}
}

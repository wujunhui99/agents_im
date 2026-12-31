// Package redisstore implements the messages context's persistence ports on a
// single Redis instance, for load-test comparison against Postgres.
//
// Layout (every key is prefixed by KeyPrefix, default "agents_im:msg:"):
//
//	{prefix}seq:{conversation}           string counter, INCR per append
//	{prefix}conv:{conversation}          hash   chat shape + max_seq + preview
//	{prefix}convs                        zset   conversation activity (ListRecent)
//	{prefix}msg:{conversation}           hash   field=seq -> message JSON
//	{prefix}msg:{conversation}:seqs      zset   seq index (ListRange)
//	{prefix}idem:{sender}\x1f{client}    string message id + payload hash
//	{prefix}msgindex                     hash   message id -> conversation\x1fseq
//	{prefix}msgcount                     string global message counter
//	{prefix}state:{user}\x1f{conv}       hash   last_read_seq/visible_start_seq
//	{prefix}stateset:{user}              set    the user's state-bearing conversations
//
// The write scripts are Lua so the seq allocation, the message row, the
// conversation preview, the idempotency mapping and the message-id index are
// one atomic operation. The idempotency mapping stores "message_id|payload_hash":
// a replay with the same payload returns the original message, a different
// payload is an idempotency conflict.
//
// Consistency model: seq is atomic across instances (INCR/Lua), reads are
// eventually consistent with concurrent writes, and the mark-read unit of work
// is serialised per process only. This is enough for a benchmark and for a
// single-writer deployment, not for a production durability guarantee.
package redisstore

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/wujunhui99/agents_im/service/messages/internal/application/port"
	domainmodel "github.com/wujunhui99/agents_im/service/messages/internal/domain/model"
	"github.com/wujunhui99/agents_im/service/messages/internal/domain/repository"
	"github.com/wujunhui99/agents_im/service/messages/internal/infrastructure/persistence/codec"
	"github.com/wujunhui99/agents_im/service/messages/internal/pipeline"
)

// DefaultKeyPrefix is the namespace every storage key uses.
const DefaultKeyPrefix = "agents_im:msg:"

// idSeparator joins the composite idempotency key and the id-index value. It is
// a control character because account ids reject NUL but may otherwise contain
// ':' (so ':' would make the composite key ambiguous).
const idSeparator = "\x1f"

var (
	errConflict    = errors.New("idempotency conflict")
	errBrokenIndex = errors.New("redis message index is inconsistent")
)

// Store is the Redis backend bundle. It implements port.Store, port.UnitOfWork
// and the pipeline's deferred StateApplier.
type Store struct {
	client *redis.Client
	prefix string

	// txMu serialises the mark-read unit of work inside this process. Redis has
	// no multi-command transaction across the generic repository seam; the
	// monotonic watermark writes make concurrent instances safe anyway.
	txMu sync.Mutex

	messagesRepo      repository.MessageRepository
	conversationsRepo repository.ConversationRepository
	statesRepo        repository.StateRepository
}

var (
	_ port.Store            = (*Store)(nil)
	_ port.UnitOfWork       = (*Store)(nil)
	_ pipeline.StateApplier = (*Store)(nil)
)

// NewStore builds the Redis adapter. keyPrefix is normalised (trailing colon
// added, empty means DefaultKeyPrefix) so callers cannot accidentally merge
// namespaces.
func NewStore(client *redis.Client, keyPrefix string) (*Store, error) {
	if client == nil {
		return nil, errors.New("redis storage client is required")
	}
	store := &Store{client: client, prefix: NormalizeKeyPrefix(keyPrefix)}
	store.messagesRepo = &messageRepository{store: store}
	store.conversationsRepo = &conversationRepository{store: store}
	store.statesRepo = &stateRepository{store: store}
	return store, nil
}

// NormalizeKeyPrefix trims the configured prefix and guarantees a trailing ':'
// so "agents_im:msg" and "agents_im:msg:" produce the same namespace.
func NormalizeKeyPrefix(raw string) string {
	prefix := strings.TrimSpace(raw)
	if prefix == "" {
		return DefaultKeyPrefix
	}
	if !strings.HasSuffix(prefix, ":") {
		prefix += ":"
	}
	return prefix
}

// KeyPrefix returns the normalised namespace (for cleanup tooling and logs).
func (s *Store) KeyPrefix() string { return s.prefix }

// Client exposes the underlying client for readiness checks.
func (s *Store) Client() *redis.Client { return s.client }

// Messages returns the message repository.
func (s *Store) Messages() repository.MessageRepository { return s.messagesRepo }

// Conversations returns the conversation repository.
func (s *Store) Conversations() repository.ConversationRepository { return s.conversationsRepo }

// States returns the state repository.
func (s *Store) States() repository.StateRepository { return s.statesRepo }

// WithinTransaction runs the callback with this store's repositories under a
// process-local mutex. It is NOT a distributed transaction: the Redis Lua
// writes are individually atomic and AdvanceLastReadSeq is monotonic, so
// concurrent instances cannot move a watermark backwards.
func (s *Store) WithinTransaction(ctx context.Context, fn func(ctx context.Context, repos port.Repositories) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.txMu.Lock()
	defer s.txMu.Unlock()
	return fn(ctx, port.Repositories{
		Messages:      s.Messages(),
		Conversations: s.Conversations(),
		States:        s.States(),
	})
}

// ApplyBatch materialises the deferred per-user state rows of committed
// messages. Append already advanced the conversation max_seq/preview, so this
// only creates missing state rows (first insert wins, idempotent replay).
func (s *Store) ApplyBatch(ctx context.Context, events []pipeline.StateEvent) error {
	if len(events) == 0 {
		return nil
	}
	now := codec.UnixMilli(time.Now())
	for _, event := range events {
		conversationID, err := domainmodel.ParseConversationID(event.ConversationID)
		if err != nil {
			continue
		}
		if exists, err := s.client.Exists(ctx, s.convKey(conversationID)).Result(); err != nil {
			return err
		} else if exists == 0 {
			continue
		}
		visibleStart := int64(0)
		if event.ChatType == domainmodel.ChatTypeGroup.String() {
			visibleStart = event.Seq - 1
			if visibleStart < 0 {
				visibleStart = 0
			}
		}
		seen := make(map[string]struct{}, len(event.VisibleUserIDs)+1)
		userIDs := make([]string, 0, len(event.VisibleUserIDs)+1)
		for _, userID := range event.VisibleUserIDs {
			if userID == "" {
				continue
			}
			seen[userID] = struct{}{}
			userIDs = append(userIDs, userID)
		}
		if event.SenderID != "" {
			if _, ok := seen[event.SenderID]; !ok {
				userIDs = append(userIDs, event.SenderID)
			}
		}
		for _, userID := range userIDs {
			boundary := visibleStart
			if userID == event.SenderID {
				boundary = 0
			}
			if _, err := ensureStateScript.Run(ctx, s.client,
				[]string{s.stateKey(userID, conversationID), s.stateSetKey(userID)},
				boundary, now, conversationID.String()).Result(); err != nil {
				return err
			}
		}
	}
	return nil
}

// Ping checks the Redis connection (readiness probe).
func (s *Store) Ping(ctx context.Context) error {
	if s == nil || s.client == nil {
		return errors.New("redis storage client is not configured")
	}
	return s.client.Ping(ctx).Err()
}

// Cleanup deletes every key under the store's prefix with SCAN + DEL. It is the
// post-benchmark reset; the scan never uses KEYS, so it is safe on a shared
// Redis. Returns the number of deleted keys.
func (s *Store) Cleanup(ctx context.Context) (int64, error) {
	if s == nil || s.client == nil {
		return 0, errors.New("redis storage client is not configured")
	}
	var deleted int64
	batch := make([]string, 0, 512)
	flush := func() error {
		if len(batch) == 0 {
			return nil
		}
		count, err := s.client.Del(ctx, batch...).Result()
		if err != nil {
			return err
		}
		deleted += count
		batch = batch[:0]
		return nil
	}
	iterator := s.client.Scan(ctx, 0, s.prefix+"*", 1000).Iterator()
	for iterator.Next(ctx) {
		batch = append(batch, iterator.Val())
		if len(batch) >= 512 {
			if err := flush(); err != nil {
				return deleted, err
			}
		}
	}
	if err := iterator.Err(); err != nil {
		return deleted, err
	}
	if err := flush(); err != nil {
		return deleted, err
	}
	return deleted, nil
}

// Close is a no-op: the client is owned by the composition root, which may share
// it with the caches and therefore closes it exactly once.
func (s *Store) Close() error { return nil }

func (s *Store) seqKey(conversationID domainmodel.ConversationID) string {
	return s.prefix + "seq:" + conversationID.String()
}

func (s *Store) convKey(conversationID domainmodel.ConversationID) string {
	return s.prefix + "conv:" + conversationID.String()
}

func (s *Store) convsKey() string { return s.prefix + "convs" }

func (s *Store) messagesKey(conversationID domainmodel.ConversationID) string {
	return s.prefix + "msg:" + conversationID.String()
}

func (s *Store) messageSeqsKey(conversationID domainmodel.ConversationID) string {
	return s.prefix + "msg:" + conversationID.String() + ":seqs"
}

func (s *Store) idemKey(senderID, clientMsgID string) string {
	return s.prefix + "idem:" + senderID + idSeparator + clientMsgID
}

func (s *Store) messageIndexKey() string { return s.prefix + "msgindex" }

func (s *Store) messageCountKey() string { return s.prefix + "msgcount" }

func (s *Store) stateKey(userID string, conversationID domainmodel.ConversationID) string {
	return s.prefix + "state:" + userID + idSeparator + conversationID.String()
}

func (s *Store) stateSetKey(userID string) string {
	return s.prefix + "stateset:" + userID
}

// execAppendScript runs the single-message atomic append and classifies the
// returned status.
func (s *Store) execAppendScript(ctx context.Context, keys []string, args ...any) (*domainmodel.Message, bool, error) {
	result, err := appendScript.Run(ctx, s.client, keys, args...).Result()
	if err != nil {
		return nil, false, err
	}
	values, ok := result.([]interface{})
	if !ok || len(values) != 2 {
		return nil, false, fmt.Errorf("unexpected append script result %T", result)
	}
	status, _ := values[0].(int64)
	payload, _ := values[1].(string)
	switch status {
	case appendFresh:
		message, err := codec.UnmarshalMessage([]byte(payload))
		return message, false, err
	case appendDedup:
		message, err := codec.UnmarshalMessage([]byte(payload))
		return message, true, err
	case appendConflict:
		return nil, false, errConflict
	case appendBrokenIndex:
		return nil, false, errBrokenIndex
	default:
		return nil, false, fmt.Errorf("unknown append script status %d", status)
	}
}

const (
	appendFresh       int64 = 0
	appendDedup       int64 = 1
	appendConflict    int64 = 2
	appendBrokenIndex int64 = 3
)

func parseInt64(raw string) int64 {
	if raw == "" {
		return 0
	}
	value, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return 0
	}
	return value
}

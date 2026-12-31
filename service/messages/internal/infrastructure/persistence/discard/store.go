// Package discard is the benchmark-only black-hole backend: it allocates seq,
// answers the write path and keeps a bounded idempotency cache, but never
// persists a message and never touches PostgreSQL or Redis.
//
// It exists to measure the upper bound of the messages write path with storage
// removed. It is NOT a correctness backend:
//   - ListRange always returns an empty page and Count returns 0;
//   - only the seq/read watermarks and the conversation preview counters are
//     kept in memory;
//   - the idempotency cache is a bounded in-process LRU with a TTL, so a replay
//     after eviction/expiry is treated as a brand new message.
//
// Enabling it requires an explicit Storage.AllowDiscard=true gate in the
// service context; the service refuses to boot otherwise.
package discard

import (
	"container/list"
	"context"
	"sync"
	"time"

	"github.com/wujunhui99/agents_im/service/messages/internal/application/port"
	domainmodel "github.com/wujunhui99/agents_im/service/messages/internal/domain/model"
	"github.com/wujunhui99/agents_im/service/messages/internal/domain/repository"
	"github.com/wujunhui99/agents_im/service/messages/internal/infrastructure/persistence/codec"
	"github.com/wujunhui99/agents_im/service/messages/internal/pipeline"
)

const (
	// DefaultIdempotencyEntries bounds the in-process idempotency cache.
	DefaultIdempotencyEntries = 100_000
	// DefaultIdempotencyTTL bounds how long a replay is deduplicated.
	DefaultIdempotencyTTL = 10 * time.Minute
)

// idempotencyKey is the messages table's unique (sender, client_msg_id) key.
type idempotencyKey struct {
	senderID    string
	clientMsgID string
}

// stateKey identifies one user's in-memory state row.
type stateKey struct {
	userID         string
	conversationID domainmodel.ConversationID
}

// conversation is the discard backend's conversation counter row: the chat
// shape, the seq watermark and the preview id (no messages behind it).
type conversation struct {
	id          domainmodel.ConversationID
	chatType    domainmodel.ChatType
	singleUserA string
	singleUserB string
	groupID     string

	maxSeq        domainmodel.Seq
	lastMessageID domainmodel.MessageID
	lastMessageAt time.Time
	updatedAt     time.Time
}

func (c *conversation) activity() time.Time {
	if !c.lastMessageAt.IsZero() {
		return c.lastMessageAt
	}
	return c.updatedAt
}

// idemEntry is the metadata kept for a deduplicated replay. The body is not
// retained: a replay carries the same payload (same payload hash), so the
// caller's content is reused and only the originally committed ids/timestamps
// are restored.
type idemEntry struct {
	message     *domainmodel.Message
	payloadHash string
	expiresAt   time.Time
}

// idemCache is a bounded LRU with a TTL per entry.
type idemCache struct {
	mu      sync.Mutex
	max     int
	ttl     time.Duration
	entries map[idempotencyKey]*list.Element
	order   *list.List // front = most recently used
}

type idemRecord struct {
	key   idempotencyKey
	entry idemEntry
}

func newIdemCache(max int, ttl time.Duration) *idemCache {
	if max <= 0 {
		max = DefaultIdempotencyEntries
	}
	if ttl <= 0 {
		ttl = DefaultIdempotencyTTL
	}
	return &idemCache{
		max:     max,
		ttl:     ttl,
		entries: make(map[idempotencyKey]*list.Element, min(max, 1024)),
		order:   list.New(),
	}
}

func (c *idemCache) get(key idempotencyKey, now time.Time) (idemEntry, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	element, ok := c.entries[key]
	if !ok {
		return idemEntry{}, false
	}
	record := element.Value.(*idemRecord)
	if !record.entry.expiresAt.IsZero() && now.After(record.entry.expiresAt) {
		c.order.Remove(element)
		delete(c.entries, key)
		return idemEntry{}, false
	}
	c.order.MoveToFront(element)
	return record.entry, true
}

func (c *idemCache) put(key idempotencyKey, entry idemEntry, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	entry.expiresAt = now.Add(c.ttl)
	if element, ok := c.entries[key]; ok {
		element.Value.(*idemRecord).entry = entry
		c.order.MoveToFront(element)
		return
	}
	element := c.order.PushFront(&idemRecord{key: key, entry: entry})
	c.entries[key] = element
	for c.order.Len() > c.max {
		back := c.order.Back()
		if back == nil {
			break
		}
		c.order.Remove(back)
		delete(c.entries, back.Value.(*idemRecord).key)
	}
}

// Config bounds the idempotency cache.
type Config struct {
	IdempotencyEntries int
	IdempotencyTTL     time.Duration
}

// Store is the discard backend. It implements port.Store, port.UnitOfWork and
// the pipeline's deferred StateApplier.
type Store struct {
	mu   sync.RWMutex
	txMu sync.Mutex

	conversations map[domainmodel.ConversationID]*conversation
	states        map[stateKey]*codec.State
	idem          *idemCache

	messagesRepo      repository.MessageRepository
	conversationsRepo repository.ConversationRepository
	statesRepo        repository.StateRepository
}

var (
	_ port.Store            = (*Store)(nil)
	_ port.UnitOfWork       = (*Store)(nil)
	_ pipeline.StateApplier = (*Store)(nil)
)

// NewStore builds the black-hole backend.
func NewStore(cfg Config) *Store {
	store := &Store{
		conversations: make(map[domainmodel.ConversationID]*conversation),
		states:        make(map[stateKey]*codec.State),
		idem:          newIdemCache(cfg.IdempotencyEntries, cfg.IdempotencyTTL),
	}
	store.messagesRepo = &messageRepository{store: store}
	store.conversationsRepo = &conversationRepository{store: store}
	store.statesRepo = &stateRepository{store: store}
	return store
}

func (s *Store) Messages() repository.MessageRepository { return s.messagesRepo }

func (s *Store) Conversations() repository.ConversationRepository { return s.conversationsRepo }

func (s *Store) States() repository.StateRepository { return s.statesRepo }

// WithinTransaction runs the callback with this store's repositories under a
// process-local mutex. No storage is involved.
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

// ApplyBatch materialises the in-memory state rows of a committed message so the
// read watermark paths (mark-read/bounds) stay usable. No message is retained.
func (s *Store) ApplyBatch(_ context.Context, events []pipeline.StateEvent) error {
	if len(events) == 0 {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now().UTC().UnixMilli()
	for _, event := range events {
		conversationID, err := domainmodel.ParseConversationID(event.ConversationID)
		if err != nil {
			continue
		}
		if _, ok := s.conversations[conversationID]; !ok {
			continue
		}
		visibleStart := int64(0)
		if event.ChatType == domainmodel.ChatTypeGroup.String() {
			visibleStart = event.Seq - 1
			if visibleStart < 0 {
				visibleStart = 0
			}
		}
		for _, userID := range event.VisibleUserIDs {
			if userID == "" {
				continue
			}
			s.ensureStateLocked(userID, conversationID, visibleStart, now)
		}
		if event.SenderID != "" {
			s.ensureStateLocked(event.SenderID, conversationID, 0, now)
		}
	}
	return nil
}

func (s *Store) ensureStateLocked(userID string, conversationID domainmodel.ConversationID, visibleStart, now int64) {
	key := stateKey{userID: userID, conversationID: conversationID}
	if _, ok := s.states[key]; ok {
		return
	}
	s.states[key] = &codec.State{VisibleStartSeq: visibleStart, UpdatedAt: now}
}

// Ping reports the discard backend as healthy.
func (s *Store) Ping(ctx context.Context) error { return ctx.Err() }

// Cleanup drops the counters and the idempotency cache.
func (s *Store) Cleanup(_ context.Context) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cleared := int64(len(s.conversations) + len(s.states))
	s.conversations = make(map[domainmodel.ConversationID]*conversation)
	s.states = make(map[stateKey]*codec.State)
	s.idem = newIdemCache(s.idem.max, s.idem.ttl)
	return cleared, nil
}

// Close is a no-op.
func (s *Store) Close() error { return nil }

func (s *Store) ensureConversationLocked(params domainmodel.Conversation) *conversation {
	if existing, ok := s.conversations[params.ID]; ok {
		return existing
	}
	now := time.Now().UTC()
	created := &conversation{
		id:          params.ID,
		chatType:    params.ChatType,
		singleUserA: params.SingleUserA,
		singleUserB: params.SingleUserB,
		groupID:     params.GroupID,
		updatedAt:   now,
	}
	s.conversations[params.ID] = created
	return created
}

func cloneMessage(message *domainmodel.Message) *domainmodel.Message {
	if message == nil {
		return nil
	}
	clone := *message
	clone.Participants = append([]string(nil), message.Participants...)
	return &clone
}

func metadataOf(message *domainmodel.Message) *domainmodel.Message {
	meta := cloneMessage(message)
	meta.Content = domainmodel.StoredContent(message.Content.Type(), "")
	meta.Participants = nil
	return meta
}

func sortedConversations(conversations map[domainmodel.ConversationID]*conversation) []*conversation {
	list := make([]*conversation, 0, len(conversations))
	for _, current := range conversations {
		list = append(list, current)
	}
	sortConversations(list)
	return list
}

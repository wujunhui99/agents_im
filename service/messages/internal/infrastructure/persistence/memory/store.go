// Package memory implements the messages context's persistence ports in process
// memory. It exists so the write/read paths can be exercised and benchmarked
// without a database: a single instance owns the whole data set, there is no
// durability and no cross-instance sharing.
//
// Semantics:
//   - one process-wide RWMutex serialises mutations and allows concurrent reads;
//   - seq is a per-conversation monotonic counter starting at 1, contiguous
//     within a process;
//   - the idempotency key (sender_id, client_msg_id) is unique and replayed
//     payloads return the original message;
//   - messages, the conversation watermarks/preview and the per-user state rows
//     live in the same address space, so a write is immediately visible to every
//     read path.
//
// Do NOT use it in production: a restart loses everything.
package memory

import (
	"context"
	"sort"
	"sync"
	"time"

	"github.com/wujunhui99/agents_im/service/messages/internal/application/port"
	"github.com/wujunhui99/agents_im/service/messages/internal/domain/model"
	"github.com/wujunhui99/agents_im/service/messages/internal/domain/repository"
	"github.com/wujunhui99/agents_im/service/messages/internal/infrastructure/persistence/codec"
	"github.com/wujunhui99/agents_im/service/messages/internal/pipeline"
)

// idempotencyKey is the messages table's unique (sender, client_msg_id) key.
type idempotencyKey struct {
	senderID    string
	clientMsgID string
}

// stateKey identifies one user's state row in a conversation.
type stateKey struct {
	userID         string
	conversationID model.ConversationID
}

// conversation is the in-memory conversation row: the immutable chat shape plus
// the seq watermarks and the last-message preview the read paths expose.
type conversation struct {
	id          model.ConversationID
	chatType    model.ChatType
	singleUserA string
	singleUserB string
	groupID     string

	maxSeq        model.Seq
	lastMessageID model.MessageID
	lastMessageAt time.Time
	createdAt     time.Time
	updatedAt     time.Time
}

// activity is the conversation ordering key (last message, else update time).
func (c *conversation) activity() time.Time {
	if !c.lastMessageAt.IsZero() {
		return c.lastMessageAt
	}
	return c.updatedAt
}

// Store is the in-process backend bundle. It implements port.Store,
// port.UnitOfWork and the pipeline's deferred StateApplier.
type Store struct {
	// mu guards every map below.
	mu sync.RWMutex
	// txMu serialises UnitOfWork callbacks (mark-read's lock/advance/re-read).
	// It is a process-local mutex, not a distributed lock.
	txMu sync.Mutex

	messages               map[model.MessageID]*model.Message
	messagesByConversation map[model.ConversationID][]*model.Message
	bySenderClient         map[idempotencyKey]model.MessageID
	conversations          map[model.ConversationID]*conversation
	states                 map[stateKey]*codec.State

	messagesRepo      repository.MessageRepository
	conversationsRepo repository.ConversationRepository
	statesRepo        repository.StateRepository

	// publicIDRegistrar is an optional hook (the memory public-id directory):
	// every minted message public id is registered for reverse resolution so a
	// trigger_server_msg_id returned to a client can be sent back to this
	// process. Nil disables the hook.
	publicIDRegistrar PublicIDRegistrar
}

// PublicIDRegistrar receives minted message public ids. It must be cheap and
// non-failing: a directory problem must never fail a message write.
type PublicIDRegistrar interface {
	RegisterMessagePublicID(internal, public string)
}

// Option customises a Store.
type Option func(*Store)

// WithPublicIDRegistrar wires the memory public-id directory so messages minted
// by this store can be resolved by their external id later.
func WithPublicIDRegistrar(registrar PublicIDRegistrar) Option {
	return func(store *Store) {
		store.publicIDRegistrar = registrar
	}
}

var (
	_ port.Store            = (*Store)(nil)
	_ port.UnitOfWork       = (*Store)(nil)
	_ pipeline.StateApplier = (*Store)(nil)
)

// NewStore builds an empty in-process store.
func NewStore(opts ...Option) *Store {
	store := &Store{
		messages:               make(map[model.MessageID]*model.Message),
		messagesByConversation: make(map[model.ConversationID][]*model.Message),
		bySenderClient:         make(map[idempotencyKey]model.MessageID),
		conversations:          make(map[model.ConversationID]*conversation),
		states:                 make(map[stateKey]*codec.State),
	}
	for _, opt := range opts {
		if opt != nil {
			opt(store)
		}
	}
	store.messagesRepo = &messageRepository{store: store}
	store.conversationsRepo = &conversationRepository{store: store}
	store.statesRepo = &stateRepository{store: store}
	return store
}

// Messages returns the message repository bound to this store.
func (s *Store) Messages() repository.MessageRepository { return s.messagesRepo }

// Conversations returns the conversation repository bound to this store.
func (s *Store) Conversations() repository.ConversationRepository { return s.conversationsRepo }

// States returns the state repository bound to this store.
func (s *Store) States() repository.StateRepository { return s.statesRepo }

// WithinTransaction runs the callback with this store's repositories while
// holding the process-local unit-of-work mutex. The memory backend has no real
// transaction: a callback that returns an error cannot roll back writes already
// performed, exactly like calling the repositories directly. The only in-tree
// caller (mark-read) reads, advances and re-reads without needing rollback.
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

// ApplyBatch materialises the deferred per-user state rows of a committed
// message. The conversation preview and max_seq are already advanced by Append,
// so only first-insert state rows remain:
//
//   - group conversations seed visible_start_seq from the seq before the
//     message (a member added later does not inherit backlog);
//   - single conversations start at 0;
//   - an existing row is never rewritten (idempotent replay).
func (s *Store) ApplyBatch(_ context.Context, events []pipeline.StateEvent) error {
	if len(events) == 0 {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	now := time.Now().UTC().UnixMilli()
	for _, event := range events {
		conversationID, err := model.ParseConversationID(event.ConversationID)
		if err != nil {
			continue
		}
		if _, ok := s.conversations[conversationID]; !ok {
			continue
		}
		visibleStart := int64(0)
		if event.ChatType == model.ChatTypeGroup.String() {
			visibleStart = event.Seq - 1
			if visibleStart < 0 {
				visibleStart = 0
			}
		}
		seen := make(map[string]struct{}, len(event.VisibleUserIDs)+1)
		for _, userID := range event.VisibleUserIDs {
			if userID == "" {
				continue
			}
			seen[userID] = struct{}{}
			s.ensureStateLocked(userID, conversationID, visibleStart, now)
		}
		// The sender is always a participant, but keep the sender-only path
		// explicit: a state row with visible_start_seq = 0.
		if event.SenderID != "" {
			if _, ok := seen[event.SenderID]; !ok {
				s.ensureStateLocked(event.SenderID, conversationID, 0, now)
			}
		}
	}
	return nil
}

func (s *Store) ensureStateLocked(userID string, conversationID model.ConversationID, visibleStart, now int64) {
	key := stateKey{userID: userID, conversationID: conversationID}
	if _, ok := s.states[key]; ok {
		return
	}
	s.states[key] = &codec.State{VisibleStartSeq: visibleStart, UpdatedAt: now}
}

// Ping reports the in-process backend as healthy. It exists so the readiness
// probe can treat every backend uniformly.
func (s *Store) Ping(ctx context.Context) error { return ctx.Err() }

// Cleanup drops every entity. It is the memory equivalent of the Redis
// SCAN+DEL cleanup: benchmark runs call it between rounds instead of restarting
// the process.
func (s *Store) Cleanup(_ context.Context) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cleared := int64(len(s.messages) + len(s.conversations) + len(s.states))
	s.messages = make(map[model.MessageID]*model.Message)
	s.messagesByConversation = make(map[model.ConversationID][]*model.Message)
	s.bySenderClient = make(map[idempotencyKey]model.MessageID)
	s.conversations = make(map[model.ConversationID]*conversation)
	s.states = make(map[stateKey]*codec.State)
	return cleared, nil
}

// Close is a no-op; it keeps the backend lifecycle uniform with Redis/Postgres.
func (s *Store) Close() error { return nil }

// ensureConversationLocked creates the conversation on first write, mirroring
// the Postgres upsert's "insert ... on conflict do nothing".
func (s *Store) ensureConversationLocked(params model.Conversation) *conversation {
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
		createdAt:   now,
		updatedAt:   now,
	}
	s.conversations[params.ID] = created
	return created
}

// cloneMessage returns a deep-enough copy for callers that may mutate the
// returned message (the write path copies Participants onto it).
func cloneMessage(message *model.Message) *model.Message {
	if message == nil {
		return nil
	}
	clone := *message
	clone.Participants = append([]string(nil), message.Participants...)
	return &clone
}

// sortedConversations returns the conversations ordered by activity desc then id
// asc, matching the Postgres conversation list ordering.
func (s *Store) sortedConversations() []*conversation {
	list := make([]*conversation, 0, len(s.conversations))
	for _, current := range s.conversations {
		list = append(list, current)
	}
	sort.Slice(list, func(i, j int) bool {
		left, right := list[i].activity(), list[j].activity()
		if !left.Equal(right) {
			return left.After(right)
		}
		return list[i].id.String() < list[j].id.String()
	})
	return list
}

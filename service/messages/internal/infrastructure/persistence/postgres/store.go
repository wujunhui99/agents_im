package postgres

import (
	"context"

	"github.com/zeromicro/go-zero/core/stores/sqlx"

	"github.com/wujunhui99/agents_im/service/messages/internal/application/port"
	domainerrors "github.com/wujunhui99/agents_im/service/messages/internal/domain/errors"
	domainmodel "github.com/wujunhui99/agents_im/service/messages/internal/domain/model"
	"github.com/wujunhui99/agents_im/service/messages/internal/domain/repository"
	"github.com/wujunhui99/agents_im/service/messages/internal/domain/service"
	"github.com/wujunhui99/agents_im/service/messages/internal/infrastructure/errormap"
	msgmodel "github.com/wujunhui99/agents_im/service/messages/internal/model"
	"github.com/wujunhui99/agents_im/service/messages/internal/writebatch"
)

// Store is the messages context's Postgres adapter and its composition point for
// the three repositories. It also implements port.UnitOfWork: one transaction
// whose callback receives session-bound repositories.
type Store struct {
	messages msgmodel.MessagesModel
	threads  msgmodel.ConversationThreadsModel
	states   msgmodel.UserConversationStatesModel

	messagesRepo      repository.MessageRepository
	conversationsRepo repository.ConversationRepository
	statesRepo        repository.StateRepository
	seqAllocator      *SeqAllocator
}

var (
	_ port.UnitOfWork = (*Store)(nil)
)

// NewStore builds the adapter. The batcher may be nil in hand-built service
// contexts; Append then fails loudly instead of writing single rows.
func NewStore(messages msgmodel.MessagesModel, threads msgmodel.ConversationThreadsModel, states msgmodel.UserConversationStatesModel, batcher *writebatch.Batcher) *Store {
	store := &Store{
		messages: messages,
		threads:  threads,
		states:   states,
	}
	store.messagesRepo = &messageRepository{messages: messages, batcher: batcher}
	store.conversationsRepo = &conversationRepository{threads: threads}
	store.statesRepo = &stateRepository{states: states}
	store.seqAllocator = &SeqAllocator{threads: threads}
	return store
}

// Messages returns the message repository bound to the root connection.
func (s *Store) Messages() repository.MessageRepository { return s.messagesRepo }

// Conversations returns the conversation repository bound to the root
// connection.
func (s *Store) Conversations() repository.ConversationRepository { return s.conversationsRepo }

// States returns the state repository bound to the root connection.
func (s *Store) States() repository.StateRepository { return s.statesRepo }

// SeqAllocator returns the explicit seq-range allocator (the write path's
// batcher owns the production allocation; this is the seam for direct callers).
func (s *Store) SeqAllocator() *SeqAllocator { return s.seqAllocator }

// WithinTransaction runs the callback in one storage transaction. Message
// appends stay on the batcher (which opens its own transaction and is how the
// group commit works); state-mutating use cases must use the repositories handed
// to the callback.
func (s *Store) WithinTransaction(ctx context.Context, fn func(ctx context.Context, repos port.Repositories) error) error {
	if s == nil || s.states == nil || s.messages == nil {
		return domainerrors.Internal("message store is not configured")
	}
	return s.messages.Transact(ctx, func(ctx context.Context, session sqlx.Session) error {
		return fn(ctx, port.Repositories{
			Messages:      s.messagesRepo,
			Conversations: s.conversationsRepo,
			States:        &stateRepository{states: s.states.WithSession(session)},
		})
	})
}

// SeqAllocator implements domain service SeqAllocator directly on the
// conversation row: one lock, one `max_seq + count` statement. It advances
// max_seq, matching the pre-segment allocation semantics.
type SeqAllocator struct {
	threads msgmodel.ConversationThreadsModel
}

var _ service.SeqAllocator = (*SeqAllocator)(nil)

func (a *SeqAllocator) Allocate(ctx context.Context, conversation domainmodel.Conversation, count int) (domainmodel.SeqRange, error) {
	if a == nil || a.threads == nil {
		return domainmodel.SeqRange{}, domainerrors.Internal("conversation repository is not configured")
	}
	upper, err := a.threads.AllocateSeqRange(ctx, conversation.ID.String(), toUpsertParams(conversation), count)
	if err != nil {
		return domainmodel.SeqRange{}, errormap.FromStorageError(err)
	}
	return domainmodel.RangeFromUpperBound(upper, count)
}

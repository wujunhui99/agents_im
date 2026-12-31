// Package port defines the application layer's outbound ports. Infrastructure
// adapters implement them; application use cases depend only on these
// interfaces (plus the domain packages), so a use case can be tested with fakes.
package port

import (
	"context"
	"time"

	"github.com/wujunhui99/agents_im/service/messages/internal/domain/event"
	"github.com/wujunhui99/agents_im/service/messages/internal/domain/model"
	"github.com/wujunhui99/agents_im/service/messages/internal/domain/repository"
)

// Clock supplies the use cases' notion of now (testable time source).
type Clock interface {
	Now() time.Time
}

// IDGenerator allocates server message ids. The chat type selects the snowflake
// routing hint (single vs group) used by downstream consumers.
type IDGenerator interface {
	NextMessageID(ctx context.Context, chatType model.ChatType) (model.MessageID, error)
}

// EventPublisher publishes domain events. Phase 1 wires a no-op publisher (no
// outbox); Phase 2 swaps in the transactional outbox publisher.
type EventPublisher interface {
	Publish(ctx context.Context, events ...event.Event) error
}

// Admission is the write path's backpressure gate. It must reject saturated
// traffic before anything is persisted.
type Admission interface {
	Admit() error
}

// StateProjector applies the derived state rows of a committed message
// (visibility marker, read pointer, conversation preview). Its implementation
// owns the async lane plus the synchronous fail-safe.
type StateProjector interface {
	Project(ctx context.Context, message *model.Message)
}

// DeliveryPublisher pushes a committed message to online recipients. Delivery is
// best-effort: clients recover missed messages by pulling.
type DeliveryPublisher interface {
	PublishMessage(ctx context.Context, message *model.Message)
}

// PublicIDEnricher fills the external public ids of a committed message before
// it is pushed or rendered. Enrichment is best-effort: the message is already
// durable, and a lookup failure must not turn a successful send into an error.
type PublicIDEnricher interface {
	// Enrich is best-effort: the message is already durable, so a lookup failure
	// must not turn a successful send into an error. Implementations log and
	// leave the field empty (callers then fall back to the internal id).
	Enrich(ctx context.Context, messages ...*model.Message)
}

// ConversationAccessChecker authorises a user's read access to a conversation.
// Single-chat membership is a domain rule; group membership is owned by the
// social context and reached through this port.
type ConversationAccessChecker interface {
	EnsureReadable(ctx context.Context, userID string, conversationID model.ConversationID) error
}

// Repositories are the persistence ports bound to one transaction, as handed to
// a UnitOfWork callback.
type Repositories struct {
	Messages      repository.MessageRepository
	Conversations repository.ConversationRepository
	States        repository.StateRepository
}

// UnitOfWork runs a callback inside one storage transaction. The callback must
// use the repositories it is given so every statement shares that transaction.
type UnitOfWork interface {
	WithinTransaction(ctx context.Context, fn func(ctx context.Context, repos Repositories) error) error
}

// Store is the storage backend bundle the composition root selects by config
// (Storage.Backend): the Postgres adapter, the Redis adapter, the in-process
// memory adapter or the benchmark-only discard adapter. Every backend implements
// the same three repository ports and the unit-of-work seam, so the application
// layer is backend-agnostic.
type Store interface {
	UnitOfWork
	Messages() repository.MessageRepository
	Conversations() repository.ConversationRepository
	States() repository.StateRepository
}

// AsyncEnqueueResult is the producer's outcome for one message.
type AsyncEnqueueResult struct {
	// Deduplicated means this (sender_id, client_msg_id) was already accepted (and
	// the mapping still exists): nothing new was queued and the ACK must reuse
	// ServerMsgID instead of the freshly generated one.
	Deduplicated bool
	// ServerMsgID is the id already assigned to this idempotency key. It equals
	// the message's own id for a fresh enqueue.
	ServerMsgID model.MessageID
	// PublicID is the external msg_... id already assigned to this idempotency
	// key (empty when the queue predates issue #704).
	PublicID string
	// Snapshot is the ORIGINAL ACK message replayed to a retry: the producer
	// stores the first enqueue's payload with the idempotency key, so the retry
	// sees exactly the first response (send_time/created_at included) instead of
	// the retry instant. Nil only for a dedupe entry written before this field
	// existed (rolling deploy).
	Snapshot *model.Message
}

// AsyncWriter is the optional seq-less write path (issue #704, behind
// MESSAGES_ASYNC_WRITE). Enqueue accepts a fully validated message and returns
// as soon as it is durably queued. It MUST reject with a domain Unavailable error
// when the queue is over its backlog threshold, before accepting the message, and
// with ErrIdempotentConflict when the same key is replayed with a different
// payload. A non-nil AsyncWriter on the send use case switches the whole write
// path to produce-only mode.
type AsyncWriter interface {
	Enqueue(ctx context.Context, message *model.Message) (AsyncEnqueueResult, error)
}

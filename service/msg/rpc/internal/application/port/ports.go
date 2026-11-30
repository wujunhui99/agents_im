// Package port defines the application layer's outbound ports. Infrastructure
// adapters implement them; application use cases depend only on these
// interfaces (plus the domain packages), so a use case can be tested with fakes.
package port

import (
	"context"
	"time"

	"github.com/wujunhui99/agents_im/service/msg/rpc/internal/domain/event"
	"github.com/wujunhui99/agents_im/service/msg/rpc/internal/domain/model"
	"github.com/wujunhui99/agents_im/service/msg/rpc/internal/domain/repository"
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

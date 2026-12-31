package command

import (
	"context"
	"time"

	domainerrors "github.com/wujunhui99/agents_im/service/messages/internal/domain/errors"
	"github.com/wujunhui99/agents_im/service/messages/internal/domain/event"
	"github.com/wujunhui99/agents_im/service/messages/internal/domain/model"
	"github.com/wujunhui99/agents_im/service/messages/internal/domain/repository"

	"github.com/wujunhui99/agents_im/service/messages/internal/application/port"
)

// MarkRead is the use case input: advance one user's read watermark.
type MarkRead struct {
	UserID         string
	ConversationID string
	HasReadSeq     int64
}

// MarkReadResult is the post-advance seq view of the conversation.
type MarkReadResult struct {
	State   model.ConversationState
	Updated bool
}

// MarkReadDeps are the handler's outbound ports.
type MarkReadDeps struct {
	States     repository.StateRepository
	UnitOfWork port.UnitOfWork
	Access     port.ConversationAccessChecker
	Clock      port.Clock
	Events     port.EventPublisher
}

// MarkReadHandler advances a read pointer under a row lock: the bound check and
// the write must be atomic, otherwise two concurrent marks could both read the
// same max seq and one could over-advance.
type MarkReadHandler struct {
	states repository.StateRepository
	uow    port.UnitOfWork
	access port.ConversationAccessChecker
	clock  port.Clock
	events port.EventPublisher
}

// NewMarkReadHandler builds the handler.
func NewMarkReadHandler(deps MarkReadDeps) *MarkReadHandler {
	return &MarkReadHandler{
		states: deps.States,
		uow:    deps.UnitOfWork,
		access: deps.Access,
		clock:  deps.Clock,
		events: deps.Events,
	}
}

// Handle executes the mark-read use case.
func (h *MarkReadHandler) Handle(ctx context.Context, cmd MarkRead) (MarkReadResult, error) {
	userID, err := model.NormalizeRequiredID(cmd.UserID, "user_id")
	if err != nil {
		return MarkReadResult{}, err
	}
	conversationID, err := model.ParseConversationID(cmd.ConversationID)
	if err != nil {
		return MarkReadResult{}, err
	}
	if err := h.ensureReadable(ctx, userID, conversationID); err != nil {
		return MarkReadResult{}, err
	}
	if cmd.HasReadSeq < 0 {
		return MarkReadResult{}, domainerrors.InvalidArgument("has_read_seq must be greater than or equal to 0")
	}
	if h.states == nil || h.uow == nil {
		return MarkReadResult{}, domainerrors.Internal("message state repository is not configured")
	}

	// Materialise the user's state row first (single-chat visibility repair), so
	// the locked read below always finds a row.
	if err := h.states.RepairDirect(ctx, userID, conversationID); err != nil {
		return MarkReadResult{}, err
	}

	var state model.ConversationState
	updated := false
	err = h.uow.WithinTransaction(ctx, func(ctx context.Context, repos port.Repositories) error {
		progress, err := repos.States.LockReadState(ctx, userID, conversationID)
		if err != nil {
			return err
		}
		target, advanced, err := progress.Advance(cmd.HasReadSeq)
		if err != nil {
			return err
		}
		updated = advanced
		if err := repos.States.AdvanceLastReadSeq(ctx, userID, conversationID, target); err != nil {
			return err
		}
		next, err := repos.States.QueryState(ctx, userID, conversationID)
		if err != nil {
			return err
		}
		state = next
		return nil
	})
	if err != nil {
		if domainerrors.IsNotFound(err) {
			return MarkReadResult{}, domainerrors.NotFound("conversation not found")
		}
		return MarkReadResult{}, err
	}

	if h.events != nil {
		readAt := time.Now().UTC()
		if h.clock != nil {
			readAt = h.clock.Now().UTC()
		}
		_ = h.events.Publish(ctx, event.MessageRead{
			UserID:         userID,
			ConversationID: conversationID.String(),
			HasReadSeq:     state.HasReadSeq.Int64(),
			MaxSeq:         state.MaxSeq.Int64(),
			Updated:        updated,
			ReadAt:         readAt,
		})
	}
	return MarkReadResult{State: state.Clone(), Updated: updated}, nil
}

func (h *MarkReadHandler) ensureReadable(ctx context.Context, userID string, conversationID model.ConversationID) error {
	if h.access == nil {
		return domainerrors.Internal("conversation access checker is not configured")
	}
	return h.access.EnsureReadable(ctx, userID, conversationID)
}

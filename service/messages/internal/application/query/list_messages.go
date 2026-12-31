package query

import (
	"context"

	domainerrors "github.com/wujunhui99/agents_im/service/messages/internal/domain/errors"
	"github.com/wujunhui99/agents_im/service/messages/internal/domain/model"
	"github.com/wujunhui99/agents_im/service/messages/internal/domain/repository"

	"github.com/wujunhui99/agents_im/service/messages/internal/application/port"
)

// ListMessagesQuery is the use case input: one page of a conversation's history
// from one user's point of view.
type ListMessagesQuery struct {
	UserID         string
	ConversationID string
	FromSeq        int64
	ToSeq          int64
	Limit          int
	Order          string
}

// ListMessagesResult is the page plus its continuation cursor.
type ListMessagesResult struct {
	Messages []*model.Message
	IsEnd    bool
	NextSeq  model.Seq
}

// ListMessagesDeps are the handler's outbound ports.
type ListMessagesDeps struct {
	Messages repository.MessageRepository
	States   repository.StateRepository
	Access   port.ConversationAccessChecker
}

// ListMessagesHandler reads a user-visible page of a conversation.
type ListMessagesHandler struct {
	messages repository.MessageRepository
	states   repository.StateRepository
	access   port.ConversationAccessChecker
}

// NewListMessagesHandler builds the handler.
func NewListMessagesHandler(deps ListMessagesDeps) *ListMessagesHandler {
	return &ListMessagesHandler{messages: deps.Messages, states: deps.States, access: deps.Access}
}

// Handle executes the pull use case. The visibility boundary and the written max
// seq clamp the requested window before it reaches storage, so a user added to a
// group later never sees the backlog.
func (h *ListMessagesHandler) Handle(ctx context.Context, q ListMessagesQuery) (ListMessagesResult, error) {
	userID, err := model.NormalizeRequiredID(q.UserID, "user_id")
	if err != nil {
		return ListMessagesResult{}, err
	}
	conversationID, err := model.ParseConversationID(q.ConversationID)
	if err != nil {
		return ListMessagesResult{}, err
	}
	if h.access == nil {
		return ListMessagesResult{}, domainerrors.Internal("conversation access checker is not configured")
	}
	if err := h.access.EnsureReadable(ctx, userID, conversationID); err != nil {
		return ListMessagesResult{}, err
	}
	pullRange, err := model.NormalizePullRange(q.FromSeq, q.ToSeq, q.Limit, q.Order)
	if err != nil {
		return ListMessagesResult{}, err
	}
	if h.states == nil || h.messages == nil {
		return ListMessagesResult{}, domainerrors.Internal("message repository is not configured")
	}

	states, err := loadStates(ctx, h.states, userID, []model.ConversationID{conversationID})
	if err != nil {
		return ListMessagesResult{}, err
	}
	if len(states) == 1 {
		if pullRange.ToSeq == 0 || pullRange.ToSeq > states[0].MaxSeq {
			pullRange.ToSeq = states[0].MaxSeq
		}
	}

	if err := h.states.RepairDirect(ctx, userID, conversationID); err != nil {
		return ListMessagesResult{}, err
	}
	bounds, err := h.states.Bounds(ctx, userID, conversationID)
	if err != nil {
		if domainerrors.IsNotFound(err) {
			return ListMessagesResult{}, domainerrors.NotFound("conversation not found")
		}
		return ListMessagesResult{}, err
	}
	fromSeq := pullRange.FromSeq
	if fromSeq <= bounds.VisibleStartSeq {
		fromSeq = bounds.VisibleStartSeq.Next()
	}
	toSeq := pullRange.ToSeq
	if toSeq <= 0 || toSeq > bounds.MaxSeq {
		toSeq = bounds.MaxSeq
	}

	page, err := h.messages.ListRange(ctx, conversationID, fromSeq, toSeq, bounds.MaxSeq, pullRange.Limit, pullRange.Order)
	if err != nil {
		return ListMessagesResult{}, err
	}
	return ListMessagesResult{Messages: page.Messages, IsEnd: page.IsEnd, NextSeq: page.NextSeq}, nil
}

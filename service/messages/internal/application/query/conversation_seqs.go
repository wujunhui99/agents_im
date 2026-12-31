package query

import (
	"context"

	domainerrors "github.com/wujunhui99/agents_im/service/messages/internal/domain/errors"
	"github.com/wujunhui99/agents_im/service/messages/internal/domain/model"
	"github.com/wujunhui99/agents_im/service/messages/internal/domain/repository"

	"github.com/wujunhui99/agents_im/service/messages/internal/application/port"
)

// ConversationSeqsQuery is the use case input: the sync view of some (or all) of
// a user's conversations.
type ConversationSeqsQuery struct {
	UserID          string
	ConversationIDs []string
}

// ConversationSeqsResult is the user-scoped seq view.
type ConversationSeqsResult struct {
	States []model.ConversationState
}

// ConversationSeqsDeps are the handler's outbound ports.
type ConversationSeqsDeps struct {
	States repository.StateRepository
	Access port.ConversationAccessChecker
}

// ConversationSeqsHandler serves the reconnect-sync read (max/has-read/unread and
// the last message per conversation).
type ConversationSeqsHandler struct {
	states repository.StateRepository
	access port.ConversationAccessChecker
}

// NewConversationSeqsHandler builds the handler.
func NewConversationSeqsHandler(deps ConversationSeqsDeps) *ConversationSeqsHandler {
	return &ConversationSeqsHandler{states: deps.States, access: deps.Access}
}

// Handle executes the seq-state query.
func (h *ConversationSeqsHandler) Handle(ctx context.Context, q ConversationSeqsQuery) (ConversationSeqsResult, error) {
	userID, err := model.NormalizeRequiredID(q.UserID, "user_id")
	if err != nil {
		return ConversationSeqsResult{}, err
	}
	if h.access == nil {
		return ConversationSeqsResult{}, domainerrors.Internal("conversation access checker is not configured")
	}

	conversationIDs := make([]model.ConversationID, 0, len(q.ConversationIDs))
	for _, raw := range q.ConversationIDs {
		conversationID, err := model.ParseConversationID(raw)
		if err != nil {
			return ConversationSeqsResult{}, err
		}
		if err := h.access.EnsureReadable(ctx, userID, conversationID); err != nil {
			return ConversationSeqsResult{}, err
		}
		conversationIDs = append(conversationIDs, conversationID)
	}

	states, err := loadStates(ctx, h.states, userID, conversationIDs)
	if err != nil {
		return ConversationSeqsResult{}, err
	}
	if len(conversationIDs) == 0 {
		states, err = filterReadable(ctx, h.access, userID, states)
		if err != nil {
			return ConversationSeqsResult{}, err
		}
	}
	return ConversationSeqsResult{States: states}, nil
}

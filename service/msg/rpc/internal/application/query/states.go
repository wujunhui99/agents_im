// Package query holds the messages context's read use cases.
package query

import (
	"context"

	domainerrors "github.com/wujunhui99/agents_im/service/msg/rpc/internal/domain/errors"
	"github.com/wujunhui99/agents_im/service/msg/rpc/internal/domain/model"
	"github.com/wujunhui99/agents_im/service/msg/rpc/internal/domain/repository"

	"github.com/wujunhui99/agents_im/service/msg/rpc/internal/application/port"
)

// statesReader loads the seq view of a set of conversations, repairing the
// user's visibility rows on the way.
//
// It is the shared read-path primitive behind both pull (one conversation) and
// seq-state sync (many conversations):
//   - an explicit id list is repaired per conversation;
//   - an empty list means "all of the user's conversations", repaired wholesale
//     when the user has no state rows yet.
func loadStates(ctx context.Context, states repository.StateRepository, userID string, conversationIDs []model.ConversationID) ([]model.ConversationState, error) {
	if states == nil {
		return nil, domainerrors.Internal("message state repository is not configured")
	}
	ids := conversationIDs
	needsTargetedRepair := len(ids) > 0
	if len(ids) == 0 {
		listed, err := states.ListConversationIDs(ctx, userID)
		if err != nil {
			return nil, err
		}
		ids = listed
		if len(ids) == 0 {
			if err := states.RepairAllDirect(ctx, userID); err != nil {
				return nil, err
			}
			ids, err = states.ListConversationIDs(ctx, userID)
			if err != nil {
				return nil, err
			}
		}
	}

	loaded := make([]model.ConversationState, 0, len(ids))
	for _, conversationID := range ids {
		if needsTargetedRepair {
			if err := states.RepairDirect(ctx, userID, conversationID); err != nil {
				return nil, err
			}
		}
		state, err := states.QueryState(ctx, userID, conversationID)
		if err != nil {
			if domainerrors.IsNotFound(err) {
				return nil, domainerrors.NotFound("conversation not found")
			}
			return nil, err
		}
		loaded = append(loaded, state.Clone())
	}
	return loaded, nil
}

// filterReadable drops the conversations the caller cannot access (forbidden or
// not found); every other failure aborts the query.
func filterReadable(ctx context.Context, access port.ConversationAccessChecker, userID string, states []model.ConversationState) ([]model.ConversationState, error) {
	filtered := make([]model.ConversationState, 0, len(states))
	for _, state := range states {
		err := access.EnsureReadable(ctx, userID, state.ConversationID)
		if err == nil {
			filtered = append(filtered, state)
			continue
		}
		code := domainerrors.CodeOf(err)
		if code == domainerrors.CodeForbidden || code == domainerrors.CodeNotFound {
			continue
		}
		return nil, err
	}
	return filtered, nil
}

package postgres

import (
	"context"

	"github.com/wujunhui99/agents_im/service/messages/internal/infrastructure/errormap"

	domainerrors "github.com/wujunhui99/agents_im/service/messages/internal/domain/errors"
	domainmodel "github.com/wujunhui99/agents_im/service/messages/internal/domain/model"
	"github.com/wujunhui99/agents_im/service/messages/internal/domain/repository"
	msgmodel "github.com/wujunhui99/agents_im/service/messages/internal/model"
)

// stateRepository implements repository.StateRepository on
// user_conversation_states. The instance handed out by the store is bound to the
// root connection; the unit of work hands out a session-bound instance instead.
type stateRepository struct {
	states msgmodel.UserConversationStatesModel
}

var _ repository.StateRepository = (*stateRepository)(nil)

func (r *stateRepository) ListConversationIDs(ctx context.Context, userID string) ([]domainmodel.ConversationID, error) {
	if r.states == nil {
		return nil, domainerrors.Internal("message state repository is not configured")
	}
	ids, err := r.states.ListConversationIDs(ctx, userID)
	if err != nil {
		return nil, errormap.FromStorageError(err)
	}
	conversations := make([]domainmodel.ConversationID, 0, len(ids))
	for _, raw := range ids {
		conversationID, err := domainmodel.ParseConversationID(raw)
		if err != nil {
			return nil, domainerrors.InternalWithCause(err)
		}
		conversations = append(conversations, conversationID)
	}
	return conversations, nil
}

func (r *stateRepository) RepairDirect(ctx context.Context, userID string, conversationID domainmodel.ConversationID) error {
	if r.states == nil {
		return domainerrors.Internal("message state repository is not configured")
	}
	if err := r.states.RepairDirect(ctx, userID, conversationID.String()); err != nil {
		return errormap.FromStorageError(err)
	}
	return nil
}

func (r *stateRepository) RepairAllDirect(ctx context.Context, userID string) error {
	if r.states == nil {
		return domainerrors.Internal("message state repository is not configured")
	}
	if err := r.states.RepairAllDirect(ctx, userID); err != nil {
		return errormap.FromStorageError(err)
	}
	return nil
}

func (r *stateRepository) LockReadState(ctx context.Context, userID string, conversationID domainmodel.ConversationID) (domainmodel.ReadProgress, error) {
	if r.states == nil {
		return domainmodel.ReadProgress{}, domainerrors.Internal("message state repository is not configured")
	}
	bounds, err := r.states.LockReadState(ctx, userID, conversationID.String())
	if err != nil {
		return domainmodel.ReadProgress{}, errormap.FromStorageError(err)
	}
	return domainmodel.ReadProgress{
		HasReadSeq:      domainmodel.Seq(bounds.HasReadSeq),
		MaxSeq:          domainmodel.Seq(bounds.MaxSeq),
		VisibleStartSeq: domainmodel.Seq(bounds.VisibleStartSeq),
	}, nil
}

func (r *stateRepository) AdvanceLastReadSeq(ctx context.Context, userID string, conversationID domainmodel.ConversationID, seq domainmodel.Seq) error {
	if r.states == nil {
		return domainerrors.Internal("message state repository is not configured")
	}
	if err := r.states.AdvanceLastReadSeq(ctx, userID, conversationID.String(), seq.Int64()); err != nil {
		return errormap.FromStorageError(err)
	}
	return nil
}

func (r *stateRepository) QueryState(ctx context.Context, userID string, conversationID domainmodel.ConversationID) (domainmodel.ConversationState, error) {
	if r.states == nil {
		return domainmodel.ConversationState{}, domainerrors.Internal("message state repository is not configured")
	}
	state, err := r.states.QuerySeqState(ctx, userID, conversationID.String())
	if err != nil {
		return domainmodel.ConversationState{}, errormap.FromStorageError(err)
	}
	return conversationStateFromRow(state)
}

func (r *stateRepository) QueryStates(ctx context.Context, userID string, conversationIDs []domainmodel.ConversationID) ([]domainmodel.ConversationState, error) {
	if r.states == nil {
		return nil, domainerrors.Internal("message state repository is not configured")
	}
	raw := make([]string, 0, len(conversationIDs))
	for _, conversationID := range conversationIDs {
		raw = append(raw, conversationID.String())
	}
	rows, err := r.states.QuerySeqStates(ctx, userID, raw)
	if err != nil {
		return nil, errormap.FromStorageError(err)
	}
	states := make([]domainmodel.ConversationState, 0, len(rows))
	for _, row := range rows {
		state, err := conversationStateFromRow(row)
		if err != nil {
			return nil, err
		}
		states = append(states, state)
	}
	return states, nil
}

func (r *stateRepository) Bounds(ctx context.Context, userID string, conversationID domainmodel.ConversationID) (domainmodel.VisibleBounds, error) {
	if r.states == nil {
		return domainmodel.VisibleBounds{}, domainerrors.Internal("message state repository is not configured")
	}
	bounds, err := r.states.UserScopedBounds(ctx, userID, conversationID.String())
	if err != nil {
		return domainmodel.VisibleBounds{}, errormap.FromStorageError(err)
	}
	return domainmodel.VisibleBounds{
		MaxSeq:          domainmodel.Seq(bounds.MaxSeq),
		VisibleStartSeq: domainmodel.Seq(bounds.VisibleStartSeq),
	}, nil
}

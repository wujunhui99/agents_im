package discard

import (
	"context"
	"sort"
	"time"

	domainerrors "github.com/wujunhui99/agents_im/service/messages/internal/domain/errors"
	domainmodel "github.com/wujunhui99/agents_im/service/messages/internal/domain/model"
	"github.com/wujunhui99/agents_im/service/messages/internal/domain/repository"
	"github.com/wujunhui99/agents_im/service/messages/internal/infrastructure/persistence/codec"
)

// stateRepository keeps the in-memory read/visible watermarks. The projections
// are intentionally approximate: without stored messages there is no authorship
// information, so UnreadCount is the seq distance inside the visibility window
// and there is no last-message preview.
type stateRepository struct {
	store *Store
}

var _ repository.StateRepository = (*stateRepository)(nil)

func (r *stateRepository) ListConversationIDs(ctx context.Context, userID string) ([]domainmodel.ConversationID, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	r.store.mu.RLock()
	defer r.store.mu.RUnlock()

	type entry struct {
		id       domainmodel.ConversationID
		activity time.Time
	}
	entries := make([]entry, 0)
	for key := range r.store.states {
		if key.userID != userID {
			continue
		}
		conv, ok := r.store.conversations[key.conversationID]
		if !ok {
			continue
		}
		entries = append(entries, entry{id: conv.id, activity: conv.activity()})
	}
	sort.Slice(entries, func(i, j int) bool {
		if !entries[i].activity.Equal(entries[j].activity) {
			return entries[i].activity.After(entries[j].activity)
		}
		return entries[i].id.String() < entries[j].id.String()
	})
	ids := make([]domainmodel.ConversationID, 0, len(entries))
	for _, item := range entries {
		ids = append(ids, item.id)
	}
	return ids, nil
}

func (r *stateRepository) RepairDirect(ctx context.Context, userID string, conversationID domainmodel.ConversationID) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	r.store.mu.Lock()
	defer r.store.mu.Unlock()
	if conv, ok := r.store.conversations[conversationID]; ok {
		r.repairLocked(userID, conv)
	}
	return nil
}

func (r *stateRepository) RepairAllDirect(ctx context.Context, userID string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	r.store.mu.Lock()
	defer r.store.mu.Unlock()
	for _, conv := range r.store.conversations {
		r.repairLocked(userID, conv)
	}
	return nil
}

func (r *stateRepository) repairLocked(userID string, conv *conversation) {
	if conv.chatType != domainmodel.ChatTypeSingle {
		return
	}
	if conv.singleUserA != userID && conv.singleUserB != userID {
		return
	}
	key := stateKey{userID: userID, conversationID: conv.id}
	state, ok := r.store.states[key]
	if !ok {
		r.store.states[key] = &codec.State{UpdatedAt: time.Now().UTC().UnixMilli()}
		return
	}
	if state.VisibleStartSeq != 0 {
		state.VisibleStartSeq = 0
		state.UpdatedAt = time.Now().UTC().UnixMilli()
	}
}

func (r *stateRepository) LockReadState(ctx context.Context, userID string, conversationID domainmodel.ConversationID) (domainmodel.ReadProgress, error) {
	if err := ctx.Err(); err != nil {
		return domainmodel.ReadProgress{}, err
	}
	r.store.mu.RLock()
	defer r.store.mu.RUnlock()
	state, conv, err := r.lookupLocked(userID, conversationID)
	if err != nil {
		return domainmodel.ReadProgress{}, err
	}
	return domainmodel.ReadProgress{
		HasReadSeq:      domainmodel.Seq(state.LastReadSeq),
		MaxSeq:          conv.maxSeq,
		VisibleStartSeq: domainmodel.Seq(state.VisibleStartSeq),
	}, nil
}

func (r *stateRepository) AdvanceLastReadSeq(ctx context.Context, userID string, conversationID domainmodel.ConversationID, seq domainmodel.Seq) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	r.store.mu.Lock()
	defer r.store.mu.Unlock()
	state, ok := r.store.states[stateKey{userID: userID, conversationID: conversationID}]
	if !ok {
		return nil
	}
	target := seq.Int64()
	if state.VisibleStartSeq > target {
		target = state.VisibleStartSeq
	}
	if target > state.LastReadSeq {
		state.LastReadSeq = target
	}
	state.UpdatedAt = time.Now().UTC().UnixMilli()
	return nil
}

func (r *stateRepository) QueryState(ctx context.Context, userID string, conversationID domainmodel.ConversationID) (domainmodel.ConversationState, error) {
	if err := ctx.Err(); err != nil {
		return domainmodel.ConversationState{}, err
	}
	r.store.mu.RLock()
	defer r.store.mu.RUnlock()
	state, conv, err := r.lookupLocked(userID, conversationID)
	if err != nil {
		return domainmodel.ConversationState{}, err
	}
	return buildState(conv, state), nil
}

func (r *stateRepository) QueryStates(ctx context.Context, userID string, conversationIDs []domainmodel.ConversationID) ([]domainmodel.ConversationState, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(conversationIDs) == 0 {
		return nil, nil
	}
	r.store.mu.RLock()
	defer r.store.mu.RUnlock()
	states := make([]domainmodel.ConversationState, 0, len(conversationIDs))
	for _, conversationID := range conversationIDs {
		state, conv, err := r.lookupLocked(userID, conversationID)
		if err != nil {
			if domainerrors.IsNotFound(err) {
				continue
			}
			return nil, err
		}
		states = append(states, buildState(conv, state))
	}
	return states, nil
}

func (r *stateRepository) Bounds(ctx context.Context, userID string, conversationID domainmodel.ConversationID) (domainmodel.VisibleBounds, error) {
	if err := ctx.Err(); err != nil {
		return domainmodel.VisibleBounds{}, err
	}
	r.store.mu.RLock()
	defer r.store.mu.RUnlock()
	state, conv, err := r.lookupLocked(userID, conversationID)
	if err != nil {
		return domainmodel.VisibleBounds{}, err
	}
	return domainmodel.VisibleBounds{
		MaxSeq:          conv.maxSeq,
		VisibleStartSeq: domainmodel.Seq(state.VisibleStartSeq),
	}, nil
}

func (r *stateRepository) lookupLocked(userID string, conversationID domainmodel.ConversationID) (*codec.State, *conversation, error) {
	conv, ok := r.store.conversations[conversationID]
	if !ok {
		return nil, nil, domainerrors.ErrNotFound
	}
	state, ok := r.store.states[stateKey{userID: userID, conversationID: conversationID}]
	if !ok {
		return nil, nil, domainerrors.ErrNotFound
	}
	return state, conv, nil
}

// buildState approximates the seq view: seq distance as unread, no preview.
func buildState(conv *conversation, state *codec.State) domainmodel.ConversationState {
	lower := state.LastReadSeq
	if state.VisibleStartSeq > lower {
		lower = state.VisibleStartSeq
	}
	unread := int64(0)
	if conv.maxSeq.Int64() > lower {
		unread = conv.maxSeq.Int64() - lower
	}
	return domainmodel.ConversationState{
		ConversationID: conv.id,
		MaxSeq:         conv.maxSeq,
		HasReadSeq:     domainmodel.Seq(state.LastReadSeq),
		UnreadCount:    unread,
	}
}

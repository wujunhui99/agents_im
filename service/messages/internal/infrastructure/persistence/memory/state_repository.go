package memory

import (
	"context"
	"sort"
	"time"

	domainerrors "github.com/wujunhui99/agents_im/service/messages/internal/domain/errors"
	domainmodel "github.com/wujunhui99/agents_im/service/messages/internal/domain/model"
	"github.com/wujunhui99/agents_im/service/messages/internal/domain/repository"
	"github.com/wujunhui99/agents_im/service/messages/internal/infrastructure/persistence/codec"
)

// stateRepository implements repository.StateRepository on the in-memory state
// rows. It reproduces the Postgres projections: the peer-authored unread count,
// the visibility boundary, the last-message preview and the max/read watermarks.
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
	r.repairDirectLocked(userID, conversationID)
	return nil
}

func (r *stateRepository) RepairAllDirect(ctx context.Context, userID string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	r.store.mu.Lock()
	defer r.store.mu.Unlock()
	for _, conv := range r.store.conversations {
		r.repairConversationLocked(userID, conv)
	}
	return nil
}

// repairDirectLocked is the single-chat visibility repair: a missing row is
// inserted with visible_start_seq = 0 and an existing non-zero boundary is reset
// to 0. Group conversations are owned by the deferred state lane, not repaired
// here (same as the Postgres adapter).
func (r *stateRepository) repairDirectLocked(userID string, conversationID domainmodel.ConversationID) {
	conv, ok := r.store.conversations[conversationID]
	if !ok {
		return
	}
	r.repairConversationLocked(userID, conv)
}

func (r *stateRepository) repairConversationLocked(userID string, conv *conversation) {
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
	return r.buildStateLocked(userID, conv, state), nil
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
		states = append(states, r.buildStateLocked(userID, conv, state))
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

// lookupLocked resolves one (user, conversation) pair. A missing conversation or
// missing state row is the same domain not-found the Postgres join reports.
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

// buildStateLocked mirrors the Postgres QuerySeqState projection.
func (r *stateRepository) buildStateLocked(userID string, conv *conversation, state *codec.State) domainmodel.ConversationState {
	result := domainmodel.ConversationState{
		ConversationID: conv.id,
		MaxSeq:         conv.maxSeq,
		HasReadSeq:     domainmodel.Seq(state.LastReadSeq),
		UnreadCount:    r.unreadCountLocked(userID, conv, state),
	}
	if conv.maxSeq > domainmodel.Seq(state.VisibleStartSeq) {
		if last, ok := r.lastMessageLocked(conv); ok {
			result.LastMessage = cloneMessage(last)
			result.MaxSeqTime = codec.UnixMilli(last.ClientSendTime)
		}
	}
	return result
}

// lastMessageLocked resolves the conversation preview by message id.
func (r *stateRepository) lastMessageLocked(conv *conversation) (*domainmodel.Message, bool) {
	if conv.lastMessageID == 0 {
		return nil, false
	}
	if message, ok := r.store.messages[conv.lastMessageID]; ok {
		return message, true
	}
	// Fall back to the newest stored message when the preview points at a row
	// that was never committed (only possible in hand-built test stores).
	list := r.store.messagesByConversation[conv.id]
	if len(list) == 0 {
		return nil, false
	}
	return list[len(list)-1], true
}

// unreadCountLocked counts peer-authored messages above the read watermark and
// inside the visibility window, exactly like the Postgres correlated subquery.
func (r *stateRepository) unreadCountLocked(userID string, conv *conversation, state *codec.State) int64 {
	lower := state.LastReadSeq
	if state.VisibleStartSeq-1 > lower {
		lower = state.VisibleStartSeq - 1
	}
	start := sort.Search(len(r.store.messagesByConversation[conv.id]), func(i int) bool {
		return r.store.messagesByConversation[conv.id][i].Seq.Int64() > lower
	})
	count := int64(0)
	for _, message := range r.store.messagesByConversation[conv.id][start:] {
		if message.Seq <= conv.maxSeq && message.SenderID != userID {
			count++
		}
	}
	return count
}

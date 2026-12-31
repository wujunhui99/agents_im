package query_test

import (
	"context"
	"sync"

	"github.com/wujunhui99/agents_im/service/messages/internal/application/port"
	domainerrors "github.com/wujunhui99/agents_im/service/messages/internal/domain/errors"
	domainmodel "github.com/wujunhui99/agents_im/service/messages/internal/domain/model"
	"github.com/wujunhui99/agents_im/service/messages/internal/domain/repository"
)

// fakeMessages captures the ListRange arguments so tests can assert the applied
// visibility/max-seq clamps.
type fakeMessages struct {
	mu        sync.Mutex
	page      domainmodel.MessagePage
	calls     int
	fromSeq   domainmodel.Seq
	toSeq     domainmodel.Seq
	maxSeq    domainmodel.Seq
	limit     int
	order     domainmodel.Order
	listError error
}

func (f *fakeMessages) Append(context.Context, *domainmodel.Message, domainmodel.Conversation) (repository.AppendResult, error) {
	return repository.AppendResult{}, nil
}

func (f *fakeMessages) AppendBatch(context.Context, []*domainmodel.Message, domainmodel.Conversation) ([]repository.AppendResult, error) {
	return nil, nil
}

func (f *fakeMessages) FindBySenderClient(context.Context, string, string) (*domainmodel.Message, error) {
	return nil, nil
}

func (f *fakeMessages) ListRange(_ context.Context, _ domainmodel.ConversationID, fromSeq, toSeq, maxSeq domainmodel.Seq, limit int, order domainmodel.Order) (domainmodel.MessagePage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	f.fromSeq, f.toSeq, f.maxSeq, f.limit, f.order = fromSeq, toSeq, maxSeq, limit, order
	return f.page, f.listError
}

func (f *fakeMessages) Count(context.Context) (int64, error) { return 0, nil }

func (f *fakeMessages) snapshot() (calls int, from, to, max domainmodel.Seq, limit int, order domainmodel.Order) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls, f.fromSeq, f.toSeq, f.maxSeq, f.limit, f.order
}

// fakeStates is an in-memory StateRepository.
type fakeStates struct {
	listed      []domainmodel.ConversationID
	states      map[string]domainmodel.ConversationState
	bounds      map[string]domainmodel.VisibleBounds
	repairCalls int
	queryCalls  int
	batchCalls  int
	queryErr    error
}

func (f *fakeStates) ListConversationIDs(context.Context, string) ([]domainmodel.ConversationID, error) {
	return f.listed, nil
}

func (f *fakeStates) RepairDirect(context.Context, string, domainmodel.ConversationID) error {
	f.repairCalls++
	return nil
}

func (f *fakeStates) RepairAllDirect(context.Context, string) error { return nil }

func (f *fakeStates) LockReadState(context.Context, string, domainmodel.ConversationID) (domainmodel.ReadProgress, error) {
	return domainmodel.ReadProgress{}, nil
}

func (f *fakeStates) AdvanceLastReadSeq(context.Context, string, domainmodel.ConversationID, domainmodel.Seq) error {
	return nil
}

func (f *fakeStates) QueryState(_ context.Context, _ string, conversationID domainmodel.ConversationID) (domainmodel.ConversationState, error) {
	f.queryCalls++
	if f.queryErr != nil {
		return domainmodel.ConversationState{}, f.queryErr
	}
	state, ok := f.states[conversationID.String()]
	if !ok {
		return domainmodel.ConversationState{}, domainerrors.ErrNotFound
	}
	return state, nil
}

func (f *fakeStates) QueryStates(_ context.Context, _ string, conversationIDs []domainmodel.ConversationID) ([]domainmodel.ConversationState, error) {
	f.batchCalls++
	if f.queryErr != nil {
		return nil, f.queryErr
	}
	states := make([]domainmodel.ConversationState, 0, len(conversationIDs))
	for _, conversationID := range conversationIDs {
		if state, ok := f.states[conversationID.String()]; ok {
			states = append(states, state)
		}
	}
	return states, nil
}

func (f *fakeStates) Bounds(_ context.Context, _ string, conversationID domainmodel.ConversationID) (domainmodel.VisibleBounds, error) {
	bounds, ok := f.bounds[conversationID.String()]
	if !ok {
		return domainmodel.VisibleBounds{}, domainerrors.ErrNotFound
	}
	return bounds, nil
}

// fakeAccess authorises everything except the conversation ids in denied.
type fakeAccess struct {
	denied map[string]bool
	err    error
	asked  []string
}

func (f *fakeAccess) EnsureReadable(_ context.Context, _ string, conversationID domainmodel.ConversationID) error {
	f.asked = append(f.asked, conversationID.String())
	if f.err != nil {
		return f.err
	}
	if f.denied[conversationID.String()] {
		return domainerrors.Forbidden("caller is not a conversation participant")
	}
	return nil
}

var _ port.ConversationAccessChecker = (*fakeAccess)(nil)

package command_test

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/wujunhui99/agents_im/service/messages/internal/application/port"
	domainerrors "github.com/wujunhui99/agents_im/service/messages/internal/domain/errors"
	domainmodel "github.com/wujunhui99/agents_im/service/messages/internal/domain/model"
	"github.com/wujunhui99/agents_im/service/messages/internal/domain/repository"
)

// fakeMessages is an in-memory MessageRepository: it owns the same external
// contract as the Postgres adapter (contiguous seq per conversation, idempotent
// replay by (sender, client_msg_id), conflict on a different payload).
type fakeMessages struct {
	mu      sync.Mutex
	rows    map[string]*domainmodel.Message
	maxSeq  map[string]int64
	appends int
}

func newFakeMessages() *fakeMessages {
	return &fakeMessages{rows: map[string]*domainmodel.Message{}, maxSeq: map[string]int64{}}
}

func fakeKey(senderID, clientMsgID string) string { return senderID + "\x00" + clientMsgID }

func (f *fakeMessages) Append(_ context.Context, message *domainmodel.Message, conversation domainmodel.Conversation) (repository.AppendResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := fakeKey(message.SenderID, message.ClientMsgID)
	if existing, ok := f.rows[key]; ok {
		if existing.PayloadHash != message.PayloadHash {
			return repository.AppendResult{}, domainerrors.ErrIdempotentConflict
		}
		return repository.AppendResult{Message: existing, Deduplicated: true}, nil
	}
	conversationID := conversation.ID.String()
	f.maxSeq[conversationID]++
	stored := *message
	stored.Seq = domainmodel.Seq(f.maxSeq[conversationID])
	stored.ServerReceivedAt = time.UnixMilli(1700000000000).UTC()
	f.rows[key] = &stored
	f.appends++
	copied := stored
	return repository.AppendResult{Message: &copied}, nil
}

// AppendBatch keeps the fake's per-conversation seq/idempotency contract: rows
// are committed in input order, a replay returns the original row.
func (f *fakeMessages) AppendBatch(ctx context.Context, messages []*domainmodel.Message, conversation domainmodel.Conversation) ([]repository.AppendResult, error) {
	results := make([]repository.AppendResult, len(messages))
	for i, message := range messages {
		result, err := f.Append(ctx, message, conversation)
		if err != nil {
			return nil, err
		}
		results[i] = result
	}
	return results, nil
}

func (f *fakeMessages) FindBySenderClient(_ context.Context, senderID, clientMsgID string) (*domainmodel.Message, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	row, ok := f.rows[fakeKey(senderID, clientMsgID)]
	if !ok {
		return nil, domainerrors.ErrNotFound
	}
	copied := *row
	return &copied, nil
}

func (f *fakeMessages) ListRange(_ context.Context, conversationID domainmodel.ConversationID, fromSeq, toSeq, _ domainmodel.Seq, limit int, _ domainmodel.Order) (domainmodel.MessagePage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	page := domainmodel.MessagePage{IsEnd: true, NextSeq: fromSeq}
	for _, row := range f.rows {
		if row.ConversationID != conversationID || row.Seq < fromSeq || row.Seq > toSeq {
			continue
		}
		if len(page.Messages) >= limit {
			page.IsEnd = false
			break
		}
		copied := *row
		page.Messages = append(page.Messages, &copied)
		page.NextSeq = row.Seq.Next()
	}
	return page, nil
}

func (f *fakeMessages) Count(context.Context) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return int64(len(f.rows)), nil
}

func (f *fakeMessages) appendCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.appends
}

// fakeStates is an in-memory StateRepository for the mark-read use case.
type fakeStates struct {
	mu          sync.Mutex
	progress    domainmodel.ReadProgress
	state       domainmodel.ConversationState
	lockErr     error
	queryErr    error
	repairCalls int
	repairErr   error
	advancedSeq domainmodel.Seq
}

func (f *fakeStates) ListConversationIDs(context.Context, string) ([]domainmodel.ConversationID, error) {
	return nil, nil
}

func (f *fakeStates) RepairDirect(context.Context, string, domainmodel.ConversationID) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.repairCalls++
	return f.repairErr
}

func (f *fakeStates) RepairAllDirect(context.Context, string) error { return nil }

func (f *fakeStates) LockReadState(context.Context, string, domainmodel.ConversationID) (domainmodel.ReadProgress, error) {
	if f.lockErr != nil {
		return domainmodel.ReadProgress{}, f.lockErr
	}
	return f.progress, nil
}

func (f *fakeStates) AdvanceLastReadSeq(_ context.Context, _ string, _ domainmodel.ConversationID, seq domainmodel.Seq) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.advancedSeq = seq
	return nil
}

func (f *fakeStates) QueryState(context.Context, string, domainmodel.ConversationID) (domainmodel.ConversationState, error) {
	if f.queryErr != nil {
		return domainmodel.ConversationState{}, f.queryErr
	}
	return f.state, nil
}

func (f *fakeStates) QueryStates(_ context.Context, _ string, conversationIDs []domainmodel.ConversationID) ([]domainmodel.ConversationState, error) {
	if f.queryErr != nil {
		return nil, f.queryErr
	}
	states := make([]domainmodel.ConversationState, 0, len(conversationIDs))
	for range conversationIDs {
		states = append(states, f.state)
	}
	return states, nil
}

func (f *fakeStates) Bounds(context.Context, string, domainmodel.ConversationID) (domainmodel.VisibleBounds, error) {
	return domainmodel.VisibleBounds{MaxSeq: f.progress.MaxSeq, VisibleStartSeq: f.progress.VisibleStartSeq}, nil
}

func (f *fakeStates) repairCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.repairCalls
}

// fakeUnitOfWork runs the callback inline, handing it the same state repository
// (an in-memory store needs no real transaction boundary to test the use case).
type fakeUnitOfWork struct {
	states *fakeStates
	calls  int
}

func (f *fakeUnitOfWork) WithinTransaction(ctx context.Context, fn func(context.Context, port.Repositories) error) error {
	f.calls++
	return fn(ctx, port.Repositories{States: f.states})
}

// fakeAccess is the read-access port.
type fakeAccess struct {
	err   error
	asked []string
}

func (f *fakeAccess) EnsureReadable(_ context.Context, _ string, conversationID domainmodel.ConversationID) error {
	f.asked = append(f.asked, conversationID.String())
	return f.err
}

// fakeIDs hands out increasing message ids.
type fakeIDs struct {
	next int64
	err  error
}

func (f *fakeIDs) NextMessageID(context.Context, domainmodel.ChatType) (domainmodel.MessageID, error) {
	if f.err != nil {
		return 0, f.err
	}
	f.next++
	return domainmodel.MessageID(f.next), nil
}

// fakeClock is a fixed clock.
type fakeClock struct{ now time.Time }

func (f fakeClock) Now() time.Time { return f.now }

// fakeAdmission is the backpressure gate.
type fakeAdmission struct{ err error }

func (f fakeAdmission) Admit() error { return f.err }

// fakeProjector records the deferred-state projections.
type fakeProjector struct{ messages []*domainmodel.Message }

func (f *fakeProjector) Project(_ context.Context, message *domainmodel.Message) {
	f.messages = append(f.messages, message)
}

// fakeDelivery records best-effort pushes.
type fakeDelivery struct{ messages []*domainmodel.Message }

func (f *fakeDelivery) PublishMessage(_ context.Context, message *domainmodel.Message) {
	f.messages = append(f.messages, message)
}

var errUnavailable = errors.New("pipeline saturated")

// fakeAsync records the optional seq-less write path's accepted messages.
type fakeAsync struct {
	messages     []*domainmodel.Message
	deduplicated bool
	existingID   domainmodel.MessageID
	snapshot     *domainmodel.Message
	err          error
	calls        int
}

func (f *fakeAsync) Enqueue(_ context.Context, message *domainmodel.Message) (port.AsyncEnqueueResult, error) {
	f.calls++
	if f.err != nil {
		return port.AsyncEnqueueResult{}, f.err
	}
	f.messages = append(f.messages, message)
	result := port.AsyncEnqueueResult{ServerMsgID: message.ID}
	if f.deduplicated {
		result.Deduplicated = true
		if f.existingID > 0 {
			result.ServerMsgID = f.existingID
		}
		result.Snapshot = f.snapshot
	}
	return result, nil
}

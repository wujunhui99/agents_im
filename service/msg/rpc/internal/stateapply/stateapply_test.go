package stateapply

import (
	"context"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/wujunhui99/agents_im/service/msg/rpc/internal/model"
	"github.com/wujunhui99/agents_im/service/msg/rpc/internal/pipeline"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

// ---- fake data layer -------------------------------------------------------

type fakeState struct {
	mu sync.Mutex
	// conversation_id -> visible rows (user -> visible_start_seq, last_read_seq)
	visible      map[string]map[string]int64
	read         map[string]int64 // "user\x00conversation" -> last_read_seq
	lastID       map[string]string
	maxSeq       map[string]int64
	txns         int
	visibleCalls int
}

func newFakeState() *fakeState {
	return &fakeState{
		visible: map[string]map[string]int64{},
		read:    map[string]int64{},
		lastID:  map[string]string{},
		maxSeq:  map[string]int64{},
	}
}

type fakeMessages struct {
	model.MessagesModel
	state *fakeState
}

func (m fakeMessages) Transact(ctx context.Context, fn func(context.Context, sqlx.Session) error) error {
	m.state.mu.Lock()
	m.state.txns++
	m.state.mu.Unlock()
	return fn(ctx, nil)
}

func (m fakeMessages) WithSession(sqlx.Session) model.MessagesModel { return m }

type fakeThreads struct {
	model.ConversationThreadsModel
	state *fakeState
}

func (t fakeThreads) WithSession(sqlx.Session) model.ConversationThreadsModel { return t }

// UpdateAfterMessage mirrors the guarded SQL: only the current last seq wins, and
// re-applying the same seq is a no-op.
func (t fakeThreads) UpdateAfterMessage(_ context.Context, conversationID, serverMsgID string, seq int64, _ time.Time) error {
	t.state.mu.Lock()
	defer t.state.mu.Unlock()
	if t.state.maxSeq[conversationID] != seq {
		return nil
	}
	t.state.lastID[conversationID] = serverMsgID
	return nil
}

type fakeStates struct {
	model.UserConversationStatesModel
	state *fakeState
}

func (s fakeStates) WithSession(sqlx.Session) model.UserConversationStatesModel { return s }

func (s fakeStates) UpsertVisible(_ context.Context, userIDs []string, conversationID string, visibleStartSeq int64) error {
	s.state.mu.Lock()
	defer s.state.mu.Unlock()
	s.state.visibleCalls++
	rows, ok := s.state.visible[conversationID]
	if !ok {
		rows = map[string]int64{}
		s.state.visible[conversationID] = rows
	}
	for _, userID := range userIDs {
		if _, exists := rows[userID]; !exists {
			rows[userID] = visibleStartSeq
			s.state.read[userID+"\x00"+conversationID] = visibleStartSeq
		}
	}
	return nil
}

func (s fakeStates) UpsertSenderRead(_ context.Context, senderID, conversationID string, seq int64) error {
	s.state.mu.Lock()
	defer s.state.mu.Unlock()
	key := senderID + "\x00" + conversationID
	if seq > s.state.read[key] {
		s.state.read[key] = seq
	}
	return nil
}

// newApplier wires the fakes and returns the Applier plus its observation state.
func newApplier() (*Applier, *fakeState) {
	state := newFakeState()
	return New(fakeMessages{state: state}, fakeThreads{state: state}, fakeStates{state: state}), state
}

func groupEvent(conversationID string, seq int64, users ...string) pipeline.StateEvent {
	return pipeline.StateEvent{
		ConversationID: conversationID,
		ChatType:       model.ChatTypeGroup,
		SenderID:       users[0],
		VisibleUserIDs: users,
		Seq:            seq,
		ServerMsgID:    strconv.FormatInt(7000+seq, 10),
		SendTime:       time.Unix(1700000000+seq, 0).UTC(),
	}
}

// seedMaxSeq simulates the synchronous AllocateSeq that already ran in the write
// path before the deferred state event was produced.
func seedMaxSeq(state *fakeState, conversationID string, seq int64) {
	state.mu.Lock()
	defer state.mu.Unlock()
	state.maxSeq[conversationID] = seq
}

// ---- tests -----------------------------------------------------------------

// TestApplyBatchWritesDerivedState is the two-phase end state: after the batch is
// applied the conversation looks exactly like the pre-#704 single transaction
// left it (visible rows for every participant, sender read pointer, preview).
func TestApplyBatchWritesDerivedState(t *testing.T) {
	applier, state := newApplier()
	const conversationID = "group:grp_1"
	seedMaxSeq(state, conversationID, 4)

	if err := applier.ApplyBatch(context.Background(), []pipeline.StateEvent{
		groupEvent(conversationID, 4, "usr_a", "usr_b", "usr_c"),
	}); err != nil {
		t.Fatalf("ApplyBatch: %v", err)
	}

	state.mu.Lock()
	defer state.mu.Unlock()
	if got := len(state.visible[conversationID]); got != 3 {
		t.Fatalf("visible rows = %d, want 3", got)
	}
	// Group conversation: visible_start_seq = seq allocated BEFORE this message (3).
	for userID, start := range state.visible[conversationID] {
		if start != 3 {
			t.Fatalf("user %s visible_start_seq = %d, want 3 (seq-1)", userID, start)
		}
	}
	// Sender's read pointer advanced to this message.
	if got := state.read["usr_a\x00"+conversationID]; got != 4 {
		t.Fatalf("sender last_read_seq = %d, want 4", got)
	}
	// Preview moved to this message.
	if got := state.lastID[conversationID]; got != strconv.FormatInt(7004, 10) {
		t.Fatalf("last_message_id = %q, want the seq-4 message", got)
	}
}

// TestSingleChatKeepsZeroVisibleStart pins the single-chat semantics: visible
// start stays 0 (unchanged from before #704).
func TestSingleChatKeepsZeroVisibleStart(t *testing.T) {
	applier, state := newApplier()
	const conversationID = "single:usr_a:usr_b"
	seedMaxSeq(state, conversationID, 1)

	event := groupEvent(conversationID, 1, "usr_a", "usr_b")
	event.ChatType = model.ChatTypeSingle
	if err := applier.ApplyOne(context.Background(), event); err != nil {
		t.Fatalf("ApplyOne: %v", err)
	}

	state.mu.Lock()
	defer state.mu.Unlock()
	for userID, start := range state.visible[conversationID] {
		if start != 0 {
			t.Fatalf("user %s single-chat visible_start_seq = %d, want 0", userID, start)
		}
	}
}

// TestApplyBatchIsIdempotent: replaying a batch (retry or idempotent send replay)
// must not change the result.
func TestApplyBatchIsIdempotent(t *testing.T) {
	applier, state := newApplier()
	const conversationID = "group:grp_1"
	seedMaxSeq(state, conversationID, 2)
	batch := []pipeline.StateEvent{groupEvent(conversationID, 2, "usr_a", "usr_b")}

	for i := 0; i < 3; i++ {
		if err := applier.ApplyBatch(context.Background(), batch); err != nil {
			t.Fatalf("ApplyBatch #%d: %v", i, err)
		}
	}

	state.mu.Lock()
	defer state.mu.Unlock()
	if got := len(state.visible[conversationID]); got != 2 {
		t.Fatalf("visible rows after replay = %d, want 2 (no duplicates)", got)
	}
	if got := state.read["usr_a\x00"+conversationID]; got != 2 {
		t.Fatalf("sender read after replay = %d, want 2", got)
	}
	if got := state.lastID[conversationID]; got != strconv.FormatInt(7002, 10) {
		t.Fatalf("last_message_id after replay = %q", got)
	}
}

// TestOlderEventCannotRewindPreview covers out-of-order application: seq 1
// arriving after seq 2 must not move the preview back.
func TestOlderEventCannotRewindPreview(t *testing.T) {
	applier, state := newApplier()
	const conversationID = "group:grp_1"
	seedMaxSeq(state, conversationID, 2) // 1 and 2 both committed

	if err := applier.ApplyOne(context.Background(), groupEvent(conversationID, 2, "usr_a", "usr_b")); err != nil {
		t.Fatalf("apply seq 2: %v", err)
	}
	if err := applier.ApplyOne(context.Background(), groupEvent(conversationID, 1, "usr_a", "usr_b")); err != nil {
		t.Fatalf("apply seq 1: %v", err)
	}

	state.mu.Lock()
	defer state.mu.Unlock()
	if got := state.lastID[conversationID]; got != strconv.FormatInt(7002, 10) {
		t.Fatalf("last_message_id = %q, want the newer seq-2 message", got)
	}
	// The read pointer is monotonic regardless of order.
	if got := state.read["usr_a\x00"+conversationID]; got != 2 {
		t.Fatalf("sender read = %d, want 2 (never rewinds)", got)
	}
}

// TestBatchIsOneTransaction proves the batch is committed as a unit: 32 events
// cost exactly one transaction, which is the point of the async lane.
func TestBatchIsOneTransaction(t *testing.T) {
	applier, state := newApplier()
	const conversationID = "group:grp_1"
	const total = 32
	seedMaxSeq(state, conversationID, total)

	batch := make([]pipeline.StateEvent, 0, total)
	for seq := int64(1); seq <= total; seq++ {
		batch = append(batch, groupEvent(conversationID, seq, "usr_a", "usr_b"))
	}
	if err := applier.ApplyBatch(context.Background(), batch); err != nil {
		t.Fatalf("ApplyBatch: %v", err)
	}

	state.mu.Lock()
	defer state.mu.Unlock()
	if state.txns != 1 {
		t.Fatalf("transactions = %d, want 1 for a %d-event batch", state.txns, total)
	}
	if got := state.lastID[conversationID]; got != strconv.FormatInt(7000+total, 10) {
		t.Fatalf("last_message_id = %q, want the last seq", got)
	}
	if got := state.read["usr_a\x00"+conversationID]; got != total {
		t.Fatalf("sender read = %d, want %d", got, total)
	}
}

// TestSeqContinuityAcrossBatch is the "seq 连续" acceptance check: applying a
// contiguous batch leaves a contiguous visible_start/read trail with no holes.
func TestSeqContinuityAcrossBatch(t *testing.T) {
	applier, state := newApplier()
	const conversationID = "group:grp_1"
	const total = 10
	seedMaxSeq(state, conversationID, total)

	for seq := int64(1); seq <= total; seq++ {
		if err := applier.ApplyOne(context.Background(), groupEvent(conversationID, seq, "usr_a")); err != nil {
			t.Fatalf("apply seq %d: %v", seq, err)
		}
	}
	state.mu.Lock()
	defer state.mu.Unlock()
	if got := state.read["usr_a\x00"+conversationID]; got != total {
		t.Fatalf("sender read = %d, want %d (no gaps)", got, total)
	}
	// The first message of a group conversation seeds visible_start_seq = 0.
	if got := state.visible[conversationID]["usr_a"]; got != 0 {
		t.Fatalf("first-event visible_start_seq = %d, want 0 (seq-1)", got)
	}
}

func TestApplyBatchEmptyIsNoop(t *testing.T) {
	applier, state := newApplier()
	if err := applier.ApplyBatch(context.Background(), nil); err != nil {
		t.Fatalf("ApplyBatch(nil): %v", err)
	}
	state.mu.Lock()
	defer state.mu.Unlock()
	if state.txns != 0 {
		t.Fatalf("empty batch opened %d transactions, want 0", state.txns)
	}
}

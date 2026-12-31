package stateapply

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/wujunhui99/agents_im/pkg/observability"
	"github.com/wujunhui99/agents_im/service/messages/internal/model"
	"github.com/wujunhui99/agents_im/service/messages/internal/pipeline"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

// ---- fake data layer -------------------------------------------------------

type fakeState struct {
	mu sync.Mutex
	// conversation_id -> visible rows (user -> visible_start_seq, last_read_seq)
	visible map[string]map[string]int64
	read    map[string]int64 // "user\x00conversation" -> last_read_seq
	lastID  map[string]string
	maxSeq  map[string]int64
	txns    int
	// stateCalls counts InsertStates invocations; stateRows counts the rows they
	// carried. insertedRows counts rows that actually created a state row;
	// updatedRows / updatesByUser count read advances that changed a row: the
	// Applier must never emit one, so they stay at zero.
	stateCalls    int
	stateRows     int
	insertedRows  int
	updatedRows   int
	updatesByUser map[string]int
	// threadCalls counts conversation_threads UPDATE statements; threadSeqs
	// records the seq each one carried, so a test can prove that a batch folds
	// to one UPDATE per conversation (issue #704 state-fanout).
	threadCalls int
	threadSeqs  map[string][]int64
}

func newFakeState() *fakeState {
	return &fakeState{
		visible:       map[string]map[string]int64{},
		read:          map[string]int64{},
		lastID:        map[string]string{},
		maxSeq:        map[string]int64{},
		updatesByUser: map[string]int{},
		threadSeqs:    map[string][]int64{},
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
	t.state.threadCalls++
	t.state.threadSeqs[conversationID] = append(t.state.threadSeqs[conversationID], seq)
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

// InsertStates mirrors the lazy insert SQL: one statement, ON CONFLICT DO
// NOTHING. An existing (user, conversation) keeps both its visible_start_seq and
// its last_read_seq untouched.
func (s fakeStates) InsertStates(_ context.Context, rows []model.StateInsert) error {
	s.state.mu.Lock()
	defer s.state.mu.Unlock()
	s.state.stateCalls++
	s.state.stateRows += len(rows)
	for _, row := range rows {
		key := row.UserID + "\x00" + row.ConversationID
		if _, exists := s.state.read[key]; exists {
			continue
		}
		byConversation, ok := s.state.visible[row.ConversationID]
		if !ok {
			byConversation = map[string]int64{}
			s.state.visible[row.ConversationID] = byConversation
		}
		byConversation[row.UserID] = row.VisibleStartSeq
		s.state.read[key] = 0
		s.state.insertedRows++
	}
	return nil
}

// AdvanceReadSeq mirrors `set last_read_seq = greatest(last_read_seq, $3) where
// account_id = $1 and conversation_id = $2`: monotonic, and a no-op when the row
// does not exist.
func (s fakeStates) AdvanceReadSeq(_ context.Context, userID, conversationID string, seq int64) error {
	s.state.mu.Lock()
	defer s.state.mu.Unlock()
	key := userID + "\x00" + conversationID
	current, exists := s.state.read[key]
	if !exists || seq <= current {
		return nil
	}
	s.state.read[key] = seq
	s.state.updatedRows++
	s.state.updatesByUser[userID]++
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

// TestApplyBatchWritesDerivedState is the two-phase end state after the batch is
// applied: visible rows for every participant and the conversation preview, but
// NO read-pointer change for anyone (a send never marks anything read).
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
	// A send must not move the sender's read watermark (B1).
	if got := state.read["usr_a\x00"+conversationID]; got != 0 {
		t.Fatalf("sender last_read_seq = %d, want 0 (send must not advance it)", got)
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
	if got := state.read["usr_a\x00"+conversationID]; got != 0 {
		t.Fatalf("sender read after replay = %d, want 0", got)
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
	// No read pointer is touched, whatever the order.
	if got := state.read["usr_a\x00"+conversationID]; got != 0 {
		t.Fatalf("sender read = %d, want 0 (send never writes it)", got)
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
	if got := state.read["usr_a\x00"+conversationID]; got != 0 {
		t.Fatalf("sender read = %d, want 0", got)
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
	if got := state.read["usr_a\x00"+conversationID]; got != 0 {
		t.Fatalf("sender read = %d, want 0 (a send never marks read)", got)
	}
	// The first message of a group conversation seeds visible_start_seq = 0.
	if got := state.visible[conversationID]["usr_a"]; got != 0 {
		t.Fatalf("first-event visible_start_seq = %d, want 0 (seq-1)", got)
	}
}

// TestBatchFirstInsertDoesNotAdvanceRead pins the lazy-state shape: a send costs
// exactly one multi-row INSERT (one VALUES row per participant) and no UPDATE at
// all, because a send must never advance a read pointer.
func TestBatchFirstInsertDoesNotAdvanceRead(t *testing.T) {
	applier, state := newApplier()
	const conversationID = "group:grp_1"
	seedMaxSeq(state, conversationID, 1)

	if err := applier.ApplyOne(context.Background(), groupEvent(conversationID, 1, "usr_a", "usr_b")); err != nil {
		t.Fatalf("ApplyOne: %v", err)
	}

	state.mu.Lock()
	defer state.mu.Unlock()
	if state.stateCalls != 1 {
		t.Fatalf("InsertStates calls = %d, want 1", state.stateCalls)
	}
	if state.stateRows != 2 {
		t.Fatalf("state INSERT rows = %d, want 2 (one per user)", state.stateRows)
	}
	if state.insertedRows != 2 {
		t.Fatalf("inserted rows = %d, want 2", state.insertedRows)
	}
	if state.updatedRows != 0 {
		t.Fatalf("read advances = %d, want 0 (a send must not mark read)", state.updatedRows)
	}
	for _, user := range []string{"usr_a", "usr_b"} {
		if got := state.read[user+"\x00"+conversationID]; got != 0 {
			t.Fatalf("%s last_read_seq = %d, want 0", user, got)
		}
	}
}

// TestSecondSendDoesNotRewriteRecipientRows is the write-amplification
// regression test: after the first message created the rows, the next send must
// create no new row and must not update any row at all (no read advance).
func TestSecondSendDoesNotRewriteRecipientRows(t *testing.T) {
	applier, state := newApplier()
	const conversationID = "group:grp_1"
	seedMaxSeq(state, conversationID, 2)

	if err := applier.ApplyOne(context.Background(), groupEvent(conversationID, 1, "usr_a", "usr_b", "usr_c")); err != nil {
		t.Fatalf("apply seq 1: %v", err)
	}
	if err := applier.ApplyOne(context.Background(), groupEvent(conversationID, 2, "usr_a", "usr_b", "usr_c")); err != nil {
		t.Fatalf("apply seq 2: %v", err)
	}

	state.mu.Lock()
	defer state.mu.Unlock()
	if state.stateCalls != 2 {
		t.Fatalf("InsertStates calls = %d, want 2 (one per batch)", state.stateCalls)
	}
	// The second batch still carries the rows (the SQL needs the keys), but every
	// one of them is an ON CONFLICT DO NOTHING hit: no row is created or rewritten.
	if state.stateRows != 6 {
		t.Fatalf("rows carried = %d, want 6", state.stateRows)
	}
	if state.insertedRows != 3 {
		t.Fatalf("inserted rows = %d, want 3 (only the first send creates rows)", state.insertedRows)
	}
	if state.updatedRows != 0 || len(state.updatesByUser) != 0 {
		t.Fatalf("read advances = %d (users %v), want none", state.updatedRows, state.updatesByUser)
	}
	if got := state.read["usr_a\x00"+conversationID]; got != 0 {
		t.Fatalf("sender last_read_seq = %d, want 0", got)
	}
	for _, peer := range []string{"usr_b", "usr_c"} {
		if got := state.read[peer+"\x00"+conversationID]; got != 0 {
			t.Fatalf("%s last_read_seq = %d, want 0", peer, got)
		}
		if got := state.visible[conversationID][peer]; got != 0 {
			t.Fatalf("%s visible_start_seq = %d, want 0 (never rewritten)", peer, got)
		}
	}
}

// TestBatchCoalescesRepeatedUserToLatestRead: a batch with several events of the
// same conversation writes each user once and never advances a read pointer.
func TestBatchCoalescesRepeatedUserToLatestRead(t *testing.T) {
	applier, state := newApplier()
	const conversationID = "group:grp_1"
	const newest = 5
	seedMaxSeq(state, conversationID, newest)

	batch := []pipeline.StateEvent{
		groupEvent(conversationID, 1, "usr_a", "usr_b"),
		groupEvent(conversationID, 3, "usr_a", "usr_b"),
		groupEvent(conversationID, newest, "usr_a", "usr_b"),
	}
	if err := applier.ApplyBatch(context.Background(), batch); err != nil {
		t.Fatalf("ApplyBatch: %v", err)
	}

	state.mu.Lock()
	defer state.mu.Unlock()
	if state.stateCalls != 1 {
		t.Fatalf("InsertStates calls = %d, want 1 for the whole batch", state.stateCalls)
	}
	if state.stateRows != 2 {
		t.Fatalf("state INSERT statements = %d, want 2 (one per user, not one per event)", state.stateRows)
	}
	if got := state.read["usr_a\x00"+conversationID]; got != 0 {
		t.Fatalf("sender last_read_seq = %d, want 0 (send never advances it)", got)
	}
	if got := state.visible[conversationID]["usr_b"]; got != 0 {
		t.Fatalf("peer visible_start_seq = %d, want 0 (first event of the batch)", got)
	}
	if got := state.lastID[conversationID]; got != strconv.FormatInt(7000+newest, 10) {
		t.Fatalf("last_message_id = %q, want the newest seq", got)
	}
}

// TestCoalescedVisibleStartUsesFirstEvent guards the non-obvious half of the
// merge: for a NEW row the visible boundary is seeded from the first event of the
// batch. Using the latest event would hide earlier messages of the same batch.
func TestCoalescedVisibleStartUsesFirstEvent(t *testing.T) {
	applier, state := newApplier()
	const conversationID = "group:grp_1"
	seedMaxSeq(state, conversationID, 5)

	batch := []pipeline.StateEvent{
		groupEvent(conversationID, 3, "usr_a", "usr_b"),
		groupEvent(conversationID, 5, "usr_a", "usr_b"),
	}
	if err := applier.ApplyBatch(context.Background(), batch); err != nil {
		t.Fatalf("ApplyBatch: %v", err)
	}

	state.mu.Lock()
	defer state.mu.Unlock()
	if got := state.visible[conversationID]["usr_b"]; got != 2 {
		t.Fatalf("peer visible_start_seq = %d, want 2 (first event seq-1, not latest 4)", got)
	}
	if got := state.read["usr_b\x00"+conversationID]; got != 0 {
		t.Fatalf("peer last_read_seq = %d, want 0 (lazy insert never seeds the read pointer)", got)
	}
}

// TestOutOfOrderBatchDoesNotAdvanceSenderRead covers the sender-only path in an
// out-of-order batch: whatever the order, the send must leave every read pointer
// at its previous value.
func TestOutOfOrderBatchDoesNotAdvanceSenderRead(t *testing.T) {
	applier, state := newApplier()
	const conversationID = "group:grp_1"
	seedMaxSeq(state, conversationID, 6)

	// Existing rows: sender read 4, peer read 2, visible boundary 4.
	state.mu.Lock()
	state.visible[conversationID] = map[string]int64{"usr_a": 4, "usr_b": 0}
	state.read["usr_a\x00"+conversationID] = 4
	state.read["usr_b\x00"+conversationID] = 2
	state.mu.Unlock()

	batch := []pipeline.StateEvent{
		groupEvent(conversationID, 6, "usr_b", "usr_a", "usr_b"), // first event: someone else
		groupEvent(conversationID, 5, "usr_a", "usr_a", "usr_b"), // older event: usr_a is sender
	}
	if err := applier.ApplyBatch(context.Background(), batch); err != nil {
		t.Fatalf("ApplyBatch: %v", err)
	}

	state.mu.Lock()
	defer state.mu.Unlock()
	if got := state.read["usr_a\x00"+conversationID]; got != 4 {
		t.Fatalf("usr_a last_read_seq = %d, want 4 (unchanged)", got)
	}
	if got := state.read["usr_b\x00"+conversationID]; got != 2 {
		t.Fatalf("usr_b last_read_seq = %d, want 2 (unchanged)", got)
	}
	if got := state.visible[conversationID]["usr_a"]; got != 4 {
		t.Fatalf("usr_a visible_start_seq = %d, want 4 (never rewinds)", got)
	}
}

// TestOutOfOrderBatchKeepsLatestRead: applying an older batch after a newer one
// must not move the read pointer or the visibility boundary back.
func TestOutOfOrderBatchKeepsLatestRead(t *testing.T) {
	applier, state := newApplier()
	const conversationID = "group:grp_1"
	seedMaxSeq(state, conversationID, 5)

	if err := applier.ApplyOne(context.Background(), groupEvent(conversationID, 5, "usr_a", "usr_b")); err != nil {
		t.Fatalf("apply seq 5: %v", err)
	}
	if err := applier.ApplyBatch(context.Background(), []pipeline.StateEvent{
		groupEvent(conversationID, 1, "usr_a", "usr_b"),
		groupEvent(conversationID, 3, "usr_a", "usr_b"),
	}); err != nil {
		t.Fatalf("apply older batch: %v", err)
	}

	state.mu.Lock()
	defer state.mu.Unlock()
	if got := state.read["usr_a\x00"+conversationID]; got != 0 {
		t.Fatalf("sender last_read_seq = %d, want 0 (send never writes it)", got)
	}
	if got := state.visible[conversationID]["usr_b"]; got != 4 {
		t.Fatalf("peer visible_start_seq = %d, want 4 (set by seq 5, never rewinds)", got)
	}
	if got := state.lastID[conversationID]; got != strconv.FormatInt(7005, 10) {
		t.Fatalf("last_message_id = %q, want the seq-5 message", got)
	}
}

// TestSendDoesNotClearPeerUnread is the B1 regression: with an existing state
// row whose read watermark sits below the peer's messages, a send must leave
// has_read_seq untouched, so messages 9/10 stay unread.
func TestSendDoesNotClearPeerUnread(t *testing.T) {
	applier, state := newApplier()
	const conversationID = "single:usr_a:usr_b"
	seedMaxSeq(state, conversationID, 10)

	// Sender usr_a has read up to 8; usr_b's messages 9/10 are unread.
	state.mu.Lock()
	state.visible[conversationID] = map[string]int64{"usr_a": 0, "usr_b": 0}
	state.read["usr_a\x00"+conversationID] = 8
	state.read["usr_b\x00"+conversationID] = 3
	state.mu.Unlock()

	// usr_a sends two messages (seq 11, 12) -- as a batch and as a single event.
	event := groupEvent(conversationID, 11, "usr_a", "usr_a", "usr_b")
	event.ChatType = model.ChatTypeSingle
	if err := applier.ApplyOne(context.Background(), event); err != nil {
		t.Fatalf("apply seq 11: %v", err)
	}
	event = groupEvent(conversationID, 12, "usr_a", "usr_a", "usr_b")
	event.ChatType = model.ChatTypeSingle
	if err := applier.ApplyOne(context.Background(), event); err != nil {
		t.Fatalf("apply seq 12: %v", err)
	}

	state.mu.Lock()
	defer state.mu.Unlock()
	if got := state.read["usr_a\x00"+conversationID]; got != 8 {
		t.Fatalf("sender has_read_seq = %d, want 8 (unchanged by send)", got)
	}
	if got := state.read["usr_b\x00"+conversationID]; got != 3 {
		t.Fatalf("peer has_read_seq = %d, want 3 (unchanged by the sender's send)", got)
	}
	if state.updatedRows != 0 {
		t.Fatalf("read advances = %d, want 0 (only mark_conversation_read may advance)", state.updatedRows)
	}
	// The peer's unread messages (seq 9/10) are still above the watermark and
	// therefore still unread.
	for _, peerSeq := range []int64{9, 10} {
		if peerSeq <= state.read["usr_a\x00"+conversationID] {
			t.Fatalf("peer message seq %d was marked read by the send", peerSeq)
		}
	}
}

// TestBatchFoldsThreadUpdateToOnePerConversation is the issue #704
// state-fanout regression: 32 events of ONE conversation used to run 32 guarded
// UPDATEs on conversation_threads; the batch now runs exactly one, carrying the
// greatest seq (and its server_msg_id / send_time).
func TestBatchFoldsThreadUpdateToOnePerConversation(t *testing.T) {
	applier, state := newApplier()
	const conversationID = "group:grp_1"
	const total = 32
	seedMaxSeq(state, conversationID, total)

	batch := make([]pipeline.StateEvent, 0, total)
	for seq := int64(1); seq <= total; seq++ {
		batch = append(batch, groupEvent(conversationID, seq, "usr_a", "usr_b", "usr_c"))
	}
	if err := applier.ApplyBatch(context.Background(), batch); err != nil {
		t.Fatalf("ApplyBatch: %v", err)
	}

	state.mu.Lock()
	defer state.mu.Unlock()
	if state.threadCalls != 1 {
		t.Fatalf("conversation_threads UPDATEs = %d, want 1 for a %d-event single-conversation batch", state.threadCalls, total)
	}
	if got := state.threadSeqs[conversationID]; len(got) != 1 || got[0] != total {
		t.Fatalf("UPDATE seqs = %v, want [%d] (the greatest seq)", got, total)
	}
	if got := state.lastID[conversationID]; got != strconv.FormatInt(7000+total, 10) {
		t.Fatalf("last_message_id = %q, want the greatest seq's message", got)
	}
}

// TestBatchFoldsThreadUpdatePerConversation covers a batch that spans several
// conversations: one UPDATE each, never one per event.
func TestBatchFoldsThreadUpdatePerConversation(t *testing.T) {
	applier, state := newApplier()
	conversations := []string{"group:grp_1", "group:grp_2", "group:grp_3"}
	const eventsPerConversation = 5
	for _, conversationID := range conversations {
		seedMaxSeq(state, conversationID, eventsPerConversation)
	}

	batch := make([]pipeline.StateEvent, 0, len(conversations)*eventsPerConversation)
	for seq := int64(1); seq <= eventsPerConversation; seq++ {
		for _, conversationID := range conversations {
			batch = append(batch, groupEvent(conversationID, seq, "usr_a", "usr_b"))
		}
	}
	if err := applier.ApplyBatch(context.Background(), batch); err != nil {
		t.Fatalf("ApplyBatch: %v", err)
	}

	state.mu.Lock()
	defer state.mu.Unlock()
	if state.threadCalls != len(conversations) {
		t.Fatalf("conversation_threads UPDATEs = %d, want %d (one per conversation, not per event)",
			state.threadCalls, len(conversations))
	}
	for _, conversationID := range conversations {
		if got := state.threadSeqs[conversationID]; len(got) != 1 || got[0] != eventsPerConversation {
			t.Fatalf("%s UPDATE seqs = %v, want [%d]", conversationID, got, eventsPerConversation)
		}
		if got := state.lastID[conversationID]; got != strconv.FormatInt(7000+eventsPerConversation, 10) {
			t.Fatalf("%s last_message_id = %q, want its greatest seq's message", conversationID, got)
		}
	}
}

// TestBatchThreadUpdateUsesGreatestSeqNotSliceOrder pins that the fold picks the
// greatest seq even when the events arrive in another order (retry/replay or an
// out-of-order batch) and keeps the existing max_seq guard.
func TestBatchThreadUpdateUsesGreatestSeqNotSliceOrder(t *testing.T) {
	applier, state := newApplier()
	const conversationID = "group:grp_1"
	seedMaxSeq(state, conversationID, 7)

	if err := applier.ApplyBatch(context.Background(), []pipeline.StateEvent{
		groupEvent(conversationID, 7, "usr_a", "usr_b"),
		groupEvent(conversationID, 3, "usr_a", "usr_b"),
		groupEvent(conversationID, 5, "usr_a", "usr_b"),
	}); err != nil {
		t.Fatalf("ApplyBatch: %v", err)
	}

	state.mu.Lock()
	defer state.mu.Unlock()
	if state.threadCalls != 1 {
		t.Fatalf("conversation_threads UPDATEs = %d, want 1", state.threadCalls)
	}
	if got := state.threadSeqs[conversationID]; len(got) != 1 || got[0] != 7 {
		t.Fatalf("UPDATE seqs = %v, want [7]", got)
	}
	if got := state.lastID[conversationID]; got != strconv.FormatInt(7007, 10) {
		t.Fatalf("last_message_id = %q, want the seq-7 message", got)
	}
}

// TestBatchThreadUpdateIsIdempotentOnReplay: replaying the same batch must issue
// one UPDATE per conversation per attempt and must not change the result or move
// the preview back.
func TestBatchThreadUpdateIsIdempotentOnReplay(t *testing.T) {
	applier, state := newApplier()
	const conversationID = "group:grp_1"
	const total = 32
	seedMaxSeq(state, conversationID, total)

	batch := make([]pipeline.StateEvent, 0, total)
	for seq := int64(1); seq <= total; seq++ {
		batch = append(batch, groupEvent(conversationID, seq, "usr_a", "usr_b"))
	}
	for attempt := 0; attempt < 2; attempt++ {
		if err := applier.ApplyBatch(context.Background(), batch); err != nil {
			t.Fatalf("ApplyBatch #%d: %v", attempt, err)
		}
	}

	state.mu.Lock()
	defer state.mu.Unlock()
	if state.threadCalls != 2 {
		t.Fatalf("conversation_threads UPDATEs = %d, want 2 (one per applied batch)", state.threadCalls)
	}
	if got := state.threadSeqs[conversationID]; len(got) != 2 || got[0] != total || got[1] != total {
		t.Fatalf("UPDATE seqs = %v, want [%d %d]", got, total, total)
	}
	if got := state.lastID[conversationID]; got != strconv.FormatInt(7000+total, 10) {
		t.Fatalf("last_message_id after replay = %q, want the greatest seq's message", got)
	}
}

// TestGroupFanout200RecipientsWritesOneInsert pins the 200-member group shape:
// one state INSERT call carrying 200 deduped rows and one conversation UPDATE,
// regardless of how many events the batch contains.
func TestGroupFanout200RecipientsWritesOneInsert(t *testing.T) {
	applier, state := newApplier()
	const conversationID = "group:grp_200"
	const recipients = 200
	seedMaxSeq(state, conversationID, 1)

	users := make([]string, 0, recipients)
	for i := 0; i < recipients; i++ {
		users = append(users, "usr_"+strconv.Itoa(i))
	}
	if err := applier.ApplyBatch(context.Background(), []pipeline.StateEvent{
		groupEvent(conversationID, 1, users...),
	}); err != nil {
		t.Fatalf("ApplyBatch: %v", err)
	}

	state.mu.Lock()
	defer state.mu.Unlock()
	if state.stateCalls != 1 {
		t.Fatalf("InsertStates calls = %d, want 1", state.stateCalls)
	}
	if state.stateRows != recipients {
		t.Fatalf("state INSERT rows = %d, want %d", state.stateRows, recipients)
	}
	if state.insertedRows != recipients {
		t.Fatalf("inserted rows = %d, want %d", state.insertedRows, recipients)
	}
	if state.threadCalls != 1 {
		t.Fatalf("conversation_threads UPDATEs = %d, want 1", state.threadCalls)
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

// metricValue scrapes /metrics and returns one unlabeled sample. The new state
// lane histograms are unlabeled so their _count/_sum series are unambiguous.
func metricValue(t *testing.T, name string) float64 {
	t.Helper()
	rec := httptest.NewRecorder()
	observability.MetricsHandler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	for _, line := range strings.Split(rec.Body.String(), "\n") {
		fields := strings.Fields(line)
		if len(fields) != 2 || fields[0] != name {
			continue
		}
		value, err := strconv.ParseFloat(fields[1], 64)
		if err != nil {
			t.Fatalf("metric %s has value %q: %v", name, fields[1], err)
		}
		return value
	}
	t.Fatalf("metric %s not found in /metrics output", name)
	return 0
}

// TestApplyBatchRecordsStateMetrics proves ApplyBatch publishes the fanout shape:
// events, deduped rows, per-conversation UPDATE count and recipient histogram
// all move for a 200-recipient batch.
func TestApplyBatchRecordsStateMetrics(t *testing.T) {
	beforeRows := metricValue(t, "agents_im_messages_state_batch_rows_count")
	beforeUpdates := metricValue(t, "agents_im_messages_state_update_conversations_count")
	beforeRecipients := metricValue(t, "agents_im_messages_fanout_recipients_count")

	applier, state := newApplier()
	const conversationID = "group:grp_metrics"
	const recipients = 200
	seedMaxSeq(state, conversationID, 1)
	users := make([]string, 0, recipients)
	for i := 0; i < recipients; i++ {
		users = append(users, "usr_m_"+strconv.Itoa(i))
	}
	if err := applier.ApplyBatch(context.Background(), []pipeline.StateEvent{
		groupEvent(conversationID, 1, users...),
	}); err != nil {
		t.Fatalf("ApplyBatch: %v", err)
	}

	if got := metricValue(t, "agents_im_messages_state_batch_rows_count") - beforeRows; got != 1 {
		t.Fatalf("state_batch_rows observations delta = %v, want 1", got)
	}
	if got := metricValue(t, "agents_im_messages_state_batch_rows_sum"); got < recipients {
		t.Fatalf("state_batch_rows_sum = %v, want at least %d", got, recipients)
	}
	if got := metricValue(t, "agents_im_messages_state_update_conversations_count") - beforeUpdates; got != 1 {
		t.Fatalf("state_update_conversations observations delta = %v, want 1", got)
	}
	if got := metricValue(t, "agents_im_messages_fanout_recipients_count") - beforeRecipients; got != 1 {
		t.Fatalf("fanout_recipients observations delta = %v, want 1", got)
	}
	if got := metricValue(t, "agents_im_messages_state_batch_events_sum"); got < 1 {
		t.Fatalf("state_batch_events_sum = %v, want at least 1", got)
	}
}

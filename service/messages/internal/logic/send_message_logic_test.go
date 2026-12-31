package logic

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/wujunhui99/agents_im/pkg/gateway/delivery"
	"github.com/wujunhui99/agents_im/pkg/idgen"
	"github.com/wujunhui99/agents_im/pkg/publicid"
	"github.com/wujunhui99/agents_im/service/messages/internal/groupsrpc"
	"github.com/wujunhui99/agents_im/service/messages/internal/model"
	"github.com/wujunhui99/agents_im/service/messages/internal/pipeline"
	"github.com/wujunhui99/agents_im/service/messages/internal/stateapply"
	"github.com/wujunhui99/agents_im/service/messages/internal/svc"
	"github.com/wujunhui99/agents_im/service/messages/internal/writebatch"
	"github.com/wujunhui99/agents_im_protocol/msg/v1"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

// ---- fake data layer -------------------------------------------------------
//
// The goctl model interfaces are large; the fakes embed them (nil) and override
// only the methods the write path and the deferred state applier use. Any
// unexpected call panics, which is itself an assertion about the write path's SQL
// surface.
//
// Since #704 the write path only touches FindBySenderClient / AllocateSeq /
// InsertReturning; InsertStates / AdvanceReadSeq / UpdateAfterMessage are reached exclusively
// through stateapply.Applier (the async state lane).

type sendTestStore struct {
	mu     sync.Mutex
	rows   map[string]*model.Messages // sender\x00client_msg_id -> row
	maxSeq map[string]int64
	lastID map[string]string
	lastAt map[string]int64 // conversation_id -> last_message_at set by UpdateAfterMessage

	inserts int

	// Deferred state observations (written by stateapply.Applier).
	visibleCall   int
	readCall      int
	visibleIDs    []string
	visibleStarts []int64
	readSeqs      []int64

	// hideExistingOnce makes the first FindBySenderClient miss an already
	// committed row, simulating a concurrent duplicate that only surfaces as the
	// unique-index violation on INSERT.
	hideExistingOnce bool
	findCalls        int
}

func newSendTestStore() *sendTestStore {
	return &sendTestStore{
		rows:   map[string]*model.Messages{},
		maxSeq: map[string]int64{},
		lastID: map[string]string{},
		lastAt: map[string]int64{},
	}
}

// snapshot / restore emulate the real transaction boundary: a batch that fails
// (unique violation, inject error) must leave no rows and must give the seq range
// back, exactly like the Postgres transaction the writebatch package uses.
func (s *sendTestStore) snapshot() (map[string]*model.Messages, map[string]int64, int) {
	rows := make(map[string]*model.Messages, len(s.rows))
	for key, row := range s.rows {
		copied := *row
		rows[key] = &copied
	}
	maxSeq := make(map[string]int64, len(s.maxSeq))
	for key, value := range s.maxSeq {
		maxSeq[key] = value
	}
	return rows, maxSeq, s.inserts
}

func (s *sendTestStore) restore(rows map[string]*model.Messages, maxSeq map[string]int64, inserts int) {
	s.rows = rows
	s.maxSeq = maxSeq
	s.inserts = inserts
}

func idempotencyKey(senderID, clientMsgID string) string {
	return senderID + "\x00" + clientMsgID
}

type sendFakeMessages struct {
	model.MessagesModel
	store *sendTestStore
}

func (f sendFakeMessages) Transact(ctx context.Context, fn func(context.Context, sqlx.Session) error) error {
	f.store.mu.Lock()
	rows, maxSeq, inserts := f.store.snapshot()
	f.store.mu.Unlock()

	err := fn(ctx, nil)
	if err != nil {
		f.store.mu.Lock()
		f.store.restore(rows, maxSeq, inserts)
		f.store.mu.Unlock()
	}
	return err
}

func (f sendFakeMessages) WithSession(sqlx.Session) model.MessagesModel { return f }

func (f sendFakeMessages) FindBySenderClient(_ context.Context, senderID, clientMsgID string) (*model.Messages, error) {
	f.store.mu.Lock()
	defer f.store.mu.Unlock()
	f.store.findCalls++
	if f.store.hideExistingOnce && f.store.findCalls == 1 {
		return nil, model.ErrNotFound
	}
	row, ok := f.store.rows[idempotencyKey(senderID, clientMsgID)]
	if !ok {
		return nil, model.ErrNotFound
	}
	copied := *row
	return &copied, nil
}

func (f sendFakeMessages) InsertReturning(_ context.Context, data *model.Messages) (*model.Messages, error) {
	inserted, err := f.InsertBatchReturning(context.Background(), []*model.Messages{data})
	if err != nil {
		return nil, err
	}
	return inserted[0], nil
}

// FindByIdempotencyKeys mirrors the single SELECT ... where (sender, client) in (...).
func (f sendFakeMessages) FindByIdempotencyKeys(_ context.Context, keys []model.IdempotencyKey) (map[model.IdempotencyKey]*model.Messages, error) {
	f.store.mu.Lock()
	defer f.store.mu.Unlock()
	f.store.findCalls++
	found := make(map[model.IdempotencyKey]*model.Messages, len(keys))
	if f.store.hideExistingOnce && f.store.findCalls == 1 {
		return found, nil
	}
	for _, key := range keys {
		row, ok := f.store.rows[idempotencyKey(key.SenderID, key.ClientMsgID)]
		if !ok {
			continue
		}
		copied := *row
		found[key] = &copied
	}
	return found, nil
}

// InsertBatchReturning mirrors one multi-row INSERT ... RETURNING: any duplicate
// key fails the whole statement (the surrounding transaction then rolls back).
func (f sendFakeMessages) InsertBatchReturning(_ context.Context, rows []*model.Messages) ([]*model.Messages, error) {
	f.store.mu.Lock()
	defer f.store.mu.Unlock()

	seen := make(map[string]struct{}, len(rows))
	for _, data := range rows {
		key := idempotencyKey(data.SenderAccountId, data.ClientMsgId)
		if _, exists := f.store.rows[key]; exists {
			return nil, &pgconn.PgError{Code: "23505", Message: "duplicate key"}
		}
		if _, duplicate := seen[key]; duplicate {
			return nil, &pgconn.PgError{Code: "23505", Message: "duplicate key"}
		}
		seen[key] = struct{}{}
	}

	inserted := make([]*model.Messages, 0, len(rows))
	for _, data := range rows {
		row := *data
		if row.ServerReceivedAt.IsZero() {
			row.ServerReceivedAt = time.Now().UTC()
		}
		cp := row
		f.store.rows[idempotencyKey(row.SenderAccountId, row.ClientMsgId)] = &cp
		inserted = append(inserted, &cp)
		f.store.inserts++
	}
	return inserted, nil
}

type sendFakeThreads struct {
	model.ConversationThreadsModel
	store *sendTestStore
}

func (f sendFakeThreads) WithSession(sqlx.Session) model.ConversationThreadsModel { return f }

// AllocateSeqRange mirrors `update conversation_threads set max_seq = max_seq + $2
// returning max_seq`: a whole [last-count+1, last] range is reserved under the
// model's lock and is what the write path commits.
func (f sendFakeThreads) AllocateSeqRange(_ context.Context, conversationID string, _ model.UpsertConversationParams, count int) (int64, error) {
	f.store.mu.Lock()
	defer f.store.mu.Unlock()
	f.store.maxSeq[conversationID] += int64(count)
	return f.store.maxSeq[conversationID], nil
}

// UpdateAfterMessage mirrors the `where conversation_id = $1 and max_seq = $2`
// guard: only the conversation's current last message may move the preview.
func (f sendFakeThreads) UpdateAfterMessage(_ context.Context, conversationID, serverMsgID string, seq int64, sendTime time.Time) error {
	f.store.mu.Lock()
	defer f.store.mu.Unlock()
	if seq != f.store.maxSeq[conversationID] {
		return nil
	}
	f.store.lastID[conversationID] = serverMsgID
	f.store.lastAt[conversationID] = sendTime.UnixMilli()
	return nil
}

type sendFakeStates struct {
	model.UserConversationStatesModel
	store *sendTestStore
}

func (f sendFakeStates) WithSession(sqlx.Session) model.UserConversationStatesModel { return f }

// InsertStates mirrors the lazy first-insert write: one statement carries the
// visible marker for every participant, and existing rows are left untouched.
// The counters keep the observable shape so the tests can assert "one visible
// write for both participants".
func (f sendFakeStates) InsertStates(_ context.Context, rows []model.StateInsert) error {
	f.store.mu.Lock()
	defer f.store.mu.Unlock()
	if len(rows) == 0 {
		return nil
	}
	f.store.visibleCall++
	f.store.visibleStarts = append(f.store.visibleStarts, rows[0].VisibleStartSeq)
	seen := make(map[string]struct{}, len(rows))
	for _, row := range rows {
		if _, ok := seen[row.UserID]; !ok {
			seen[row.UserID] = struct{}{}
			f.store.visibleIDs = append(f.store.visibleIDs, row.UserID)
		}
	}
	return nil
}

// AdvanceReadSeq mirrors `last_read_seq = greatest(last_read_seq, seq)`: it is
// issued once per sender, and the observer records the seq for assertions.
func (f sendFakeStates) AdvanceReadSeq(_ context.Context, _ string, _ string, seq int64) error {
	f.store.mu.Lock()
	defer f.store.mu.Unlock()
	f.store.readCall++
	f.store.readSeqs = append(f.store.readSeqs, seq)
	return nil
}

// ---- fake gateway pusher ---------------------------------------------------

type deliveredEvent struct {
	conversationID string
	recipientIDs   []string
	payload        []byte
}

type fakePusher struct {
	mu     sync.Mutex
	events []deliveredEvent
}

func (p *fakePusher) PushBatch(_ context.Context, events []pipeline.Event) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, event := range events {
		p.events = append(p.events, deliveredEvent{
			conversationID: event.ConversationID,
			recipientIDs:   append([]string(nil), event.RecipientIDs...),
			payload:        append([]byte(nil), event.Payload...),
		})
	}
	return nil
}

func (p *fakePusher) snapshot() []deliveredEvent {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]deliveredEvent(nil), p.events...)
}

// ---- helpers ---------------------------------------------------------------

func mustTestWriteBatcher(t *testing.T, messages model.MessagesModel, threads model.ConversationThreadsModel) *writebatch.Batcher {
	t.Helper()
	batcher, err := writebatch.New(messages, threads, writebatch.Config{MaxBatch: 32})
	if err != nil {
		t.Fatalf("build write batcher: %v", err)
	}
	return batcher
}

func mustTestMsgIDGen(t *testing.T) *idgen.RoutedFlake {
	t.Helper()
	gen, err := idgen.NewRoutedFlake(idgen.RoutedFlakeConfig{HintBits: 1, MachineBits: 10, MachineID: 0})
	if err != nil {
		t.Fatalf("build test msg id generator: %v", err)
	}
	return gen
}

// fakeFriendshipChecker answers single-chat friendship checks and counts RPCs so
// tests can prove the relation cache short-circuits them.
type fakeFriendshipChecker struct {
	mu      sync.Mutex
	friends bool
	err     error
	calls   int
	lastA   string
	lastB   string
}

func (f *fakeFriendshipChecker) AreFriends(_ context.Context, userID, friendID string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	f.lastA, f.lastB = userID, friendID
	return f.friends, f.err
}

func (f *fakeFriendshipChecker) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

type sendTestEnv struct {
	svcCtx  *svc.ServiceContext
	store   *sendTestStore
	pusher  *fakePusher
	pipe    *pipeline.Pipeline
	friends *fakeFriendshipChecker
	applier *stateapply.Applier
}

func newSendTestEnv(t *testing.T, buffer int) *sendTestEnv {
	t.Helper()
	return newSendTestEnvWithFriends(t, buffer, true)
}

func newSendTestEnvWithFriends(t *testing.T, buffer int, friends bool) *sendTestEnv {
	t.Helper()
	store := newSendTestStore()
	pusher := &fakePusher{}
	friendship := &fakeFriendshipChecker{friends: friends}

	messages := sendFakeMessages{store: store}
	threads := sendFakeThreads{store: store}
	states := sendFakeStates{store: store}
	applier := stateapply.New(messages, threads, states)
	batcher := mustTestWriteBatcher(t, messages, threads)

	pipe, err := pipeline.New(pipeline.Config{Buffer: buffer, Workers: 1, EnqueueTimeout: time.Second}, pusher, applier)
	if err != nil {
		t.Fatalf("build pipeline: %v", err)
	}
	pipe.Start()
	t.Cleanup(func() { _ = pipe.Shutdown() })

	return &sendTestEnv{
		svcCtx: &svc.ServiceContext{
			Messages:     messages,
			Threads:      threads,
			States:       states,
			MsgIDGen:     mustTestMsgIDGen(t),
			Pipeline:     pipe,
			StateApplier: applier,
			WriteBatcher: batcher,
			Friends:      friendship,
		},
		store:   store,
		pusher:  pusher,
		pipe:    pipe,
		friends: friendship,
		applier: applier,
	}
}

// waitForStateRows waits until the async state lane has applied wantVisible /
// wantRead state writes (the two-phase write defers them past the ACK).
func (e *sendTestEnv) waitForStateRows(t *testing.T, wantVisible, wantRead int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		e.store.mu.Lock()
		visible, read := e.store.visibleCall, e.store.readCall
		e.store.mu.Unlock()
		if visible >= wantVisible && read >= wantRead {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	e.store.mu.Lock()
	visible, read := e.store.visibleCall, e.store.readCall
	e.store.mu.Unlock()
	t.Fatalf("timed out waiting for deferred state rows: visible=%d (want %d) read=%d (want %d)",
		visible, wantVisible, read, wantRead)
}

func (e *sendTestEnv) waitForDeliveries(t *testing.T, want int) []deliveredEvent {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if got := e.pusher.snapshot(); len(got) >= want {
			return got
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %d deliveries, got %d", want, len(e.pusher.snapshot()))
	return nil
}

func singleTextRequest(clientMsgID, content string) *msg.SendMessageRequest {
	return &msg.SendMessageRequest{
		SenderId:    "usr_alice",
		ReceiverId:  "usr_bob",
		ChatType:    "single",
		ClientMsgId: clientMsgID,
		ContentType: "text",
		Content:     content,
	}
}

// ---- write path tests ------------------------------------------------------

// TestSendMessagePersistsSynchronouslyAndAcksRealSeq covers the core contract:
// the transaction assigns seq 1, the ACK carries it (no seq=0 placeholder), and
// the committed message's delivery event reaches the gateway fan-out.
func TestSendMessagePersistsSynchronouslyAndAcksRealSeq(t *testing.T) {
	env := newSendTestEnv(t, 64)

	resp, err := NewSendMessageLogic(context.Background(), env.svcCtx).SendMessage(singleTextRequest("cmid-1", "hello"))
	if err != nil {
		t.Fatalf("SendMessage: %v", err)
	}
	message := resp.GetMessage()
	if message.GetSeq() != 1 {
		t.Fatalf("ACK seq = %d, want real seq 1", message.GetSeq())
	}
	if resp.GetDeduplicated() {
		t.Fatal("first send must not be marked deduplicated")
	}
	if message.GetConversationId() != "single:usr_alice:usr_bob" {
		t.Fatalf("conversation = %q", message.GetConversationId())
	}
	if message.GetContent() != "hello" {
		t.Fatalf("content = %q", message.GetContent())
	}
	if message.GetServerMsgId() == "" {
		t.Fatal("server_msg_id is empty")
	}

	// The critical path wrote the message and allocated seq 1; the derived state
	// rows (visible/thread preview) land asynchronously (issue #704 P1). No read
	// pointer is advanced by the send (B1).
	env.store.mu.Lock()
	inserts := env.store.inserts
	maxSeq := env.store.maxSeq["single:usr_alice:usr_bob"]
	env.store.mu.Unlock()
	if inserts != 1 || maxSeq != 1 {
		t.Fatalf("critical path mismatch inserts=%d maxSeq=%d, want 1/1", inserts, maxSeq)
	}

	env.waitForStateRows(t, 1, 0)
	env.store.mu.Lock()
	lastID := env.store.lastID["single:usr_alice:usr_bob"]
	visibleIDs := append([]string(nil), env.store.visibleIDs...)
	visibleStarts := append([]int64(nil), env.store.visibleStarts...)
	readSeqs := append([]int64(nil), env.store.readSeqs...)
	env.store.mu.Unlock()
	// The ACK carries the external msg_... id; the thread's internal FK keeps the
	// legacy numeric message_id (issue #704: inner keys never leave the service).
	if !publicid.IsPublicID(message.GetServerMsgId()) {
		t.Fatalf("server_msg_id = %q, want a msg_ public id", message.GetServerMsgId())
	}
	if lastID == "" || lastID == message.GetServerMsgId() {
		t.Fatalf("thread last_message_id = %q, want the internal numeric id", lastID)
	}
	if len(visibleIDs) != 2 {
		t.Fatalf("visible participants = %v, want sender+receiver", visibleIDs)
	}
	// Single chats keep visible_start_seq = 0 (unchanged from before #704).
	if len(visibleStarts) != 1 || visibleStarts[0] != 0 {
		t.Fatalf("single-chat visible_start_seq = %v, want [0]", visibleStarts)
	}
	if len(readSeqs) != 0 {
		t.Fatalf("sender read seq = %v, want none (a send must not advance has_read_seq)", readSeqs)
	}

	events := env.waitForDeliveries(t, 1)
	got := events[0]
	if got.conversationID != "single:usr_alice:usr_bob" {
		t.Fatalf("delivery conversation = %q", got.conversationID)
	}
	if len(got.recipientIDs) != 2 || got.recipientIDs[0] != "usr_alice" || got.recipientIDs[1] != "usr_bob" {
		t.Fatalf("delivery recipients = %v", got.recipientIDs)
	}
	var event delivery.Event
	if err := json.Unmarshal(got.payload, &event); err != nil {
		t.Fatalf("decode delivery payload: %v", err)
	}
	if event.Type != delivery.EventMessageReceived {
		t.Fatalf("delivery type = %q", event.Type)
	}
	if event.Data.Seq != 1 || event.Data.ServerMsgID != message.GetServerMsgId() || event.Data.ClientMsgID != "cmid-1" {
		t.Fatalf("delivery data mismatch: %+v", event.Data)
	}
	if event.Data.Content != `{"text":"hello"}` {
		t.Fatalf("delivery content = %q", event.Data.Content)
	}
	if event.Data.SendTime == 0 || event.Data.CreatedAt == 0 {
		t.Fatalf("delivery timestamps missing: %+v", event.Data)
	}
}

// TestSendMessageAssignsMonotonicSeqPerConversation verifies seq comes from the
// conversation row lock, not a placeholder.
func TestSendMessageAssignsMonotonicSeqPerConversation(t *testing.T) {
	env := newSendTestEnv(t, 64)
	logic := NewSendMessageLogic(context.Background(), env.svcCtx)

	first, err := logic.SendMessage(singleTextRequest("cmid-a", "one"))
	if err != nil {
		t.Fatalf("first send: %v", err)
	}
	second, err := logic.SendMessage(singleTextRequest("cmid-b", "two"))
	if err != nil {
		t.Fatalf("second send: %v", err)
	}
	if first.GetMessage().GetSeq() != 1 || second.GetMessage().GetSeq() != 2 {
		t.Fatalf("seqs = %d,%d, want 1,2", first.GetMessage().GetSeq(), second.GetMessage().GetSeq())
	}
	if first.GetMessage().GetServerMsgId() == second.GetMessage().GetServerMsgId() {
		t.Fatal("server_msg_id must be unique per message")
	}
}

// TestSendMessageConcurrentSameConversationSeqIsUniqueAndContiguous is the
// group-commit guarantee end to end (issue #704 P1 批量 seq 分配）：N concurrent
// sends on ONE conversation - folded into a batch of per-conversation group
// commits - must still receive distinct, gap-free seqs, and the conversation's
// final max_seq must equal the number of committed messages.
func TestSendMessageConcurrentSameConversationSeqIsUniqueAndContiguous(t *testing.T) {
	const total = 24
	env := newSendTestEnv(t, 256)
	logic := NewSendMessageLogic(context.Background(), env.svcCtx)

	seqs := make([]int64, total)
	errs := make([]error, total)
	var wg sync.WaitGroup
	for i := 0; i < total; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			resp, err := logic.SendMessage(singleTextRequest(fmt.Sprintf("cmid-concurrent-%d", i), "hello"))
			if err != nil {
				errs[i] = err
				return
			}
			seqs[i] = resp.GetMessage().GetSeq()
		}(i)
	}
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Fatalf("concurrent send %d: %v", i, err)
		}
	}
	seen := make(map[int64]struct{}, total)
	for _, seq := range seqs {
		if seq <= 0 {
			t.Fatalf("send returned invalid seq %d (all: %v)", seq, seqs)
		}
		if _, duplicate := seen[seq]; duplicate {
			t.Fatalf("duplicate seq %d (all: %v)", seq, seqs)
		}
		seen[seq] = struct{}{}
	}
	for seq := int64(1); seq <= total; seq++ {
		if _, ok := seen[seq]; !ok {
			t.Fatalf("missing seq %d, seqs are not contiguous: %v", seq, seqs)
		}
	}

	env.store.mu.Lock()
	maxSeq := env.store.maxSeq["single:usr_alice:usr_bob"]
	inserts := env.store.inserts
	env.store.mu.Unlock()
	if maxSeq != total || inserts != total {
		t.Fatalf("committed max_seq=%d inserts=%d, want %d/%d (no gap, no lost row)", maxSeq, inserts, total, total)
	}
}

// TestSendMessageIdempotentReplayReturnsOriginalSeq covers retry semantics: the
// same (sender, client_msg_id, payload) returns the original message seq and is
// NOT delivered a second time.
func TestSendMessageIdempotentReplayReturnsOriginalSeq(t *testing.T) {
	env := newSendTestEnv(t, 64)
	logic := NewSendMessageLogic(context.Background(), env.svcCtx)

	first, err := logic.SendMessage(singleTextRequest("cmid-dup", "hello"))
	if err != nil {
		t.Fatalf("first send: %v", err)
	}
	replay, err := logic.SendMessage(singleTextRequest("cmid-dup", "hello"))
	if err != nil {
		t.Fatalf("replay send: %v", err)
	}
	if !replay.GetDeduplicated() {
		t.Fatal("replay must be marked deduplicated")
	}
	if replay.GetMessage().GetSeq() != first.GetMessage().GetSeq() ||
		replay.GetMessage().GetServerMsgId() != first.GetMessage().GetServerMsgId() {
		t.Fatalf("replay returned a different message: %+v vs %+v", replay.GetMessage(), first.GetMessage())
	}

	// Drain and assert exactly one delivery (a replay must not re-push).
	if err := env.pipe.Shutdown(); err != nil {
		t.Fatalf("shutdown: %v", err)
	}
	if got := len(env.pusher.snapshot()); got != 1 {
		t.Fatalf("deliveries = %d, want 1 (replay must not enqueue)", got)
	}
	env.store.mu.Lock()
	inserts := env.store.inserts
	env.store.mu.Unlock()
	if inserts != 1 {
		t.Fatalf("inserts = %d, want 1", inserts)
	}
}

// TestSendMessageIdempotencyConflictRejectsSameKeyDifferentPayload mirrors the
// existing payload-hash contract.
func TestSendMessageIdempotencyConflictRejectsSameKeyDifferentPayload(t *testing.T) {
	env := newSendTestEnv(t, 64)
	logic := NewSendMessageLogic(context.Background(), env.svcCtx)

	if _, err := logic.SendMessage(singleTextRequest("cmid-conflict", "hello")); err != nil {
		t.Fatalf("first send: %v", err)
	}
	_, err := logic.SendMessage(singleTextRequest("cmid-conflict", "different"))
	if err == nil {
		t.Fatal("expected idempotency conflict")
	}
	if st, _ := status.FromError(err); st.Code() != codes.AlreadyExists {
		t.Fatalf("code = %v, want AlreadyExists", st.Code())
	}
}

// TestSendMessageConcurrentDuplicateResolvesViaUniqueIndex exercises the INSERT
// 23505 branch: a duplicate that was invisible to the pre-check is re-read and
// returned as deduplicated instead of surfacing a raw DB error.
func TestSendMessageConcurrentDuplicateResolvesViaUniqueIndex(t *testing.T) {
	env := newSendTestEnv(t, 64)
	logic := NewSendMessageLogic(context.Background(), env.svcCtx)

	first, err := logic.SendMessage(singleTextRequest("cmid-race", "hello"))
	if err != nil {
		t.Fatalf("first send: %v", err)
	}
	env.store.mu.Lock()
	env.store.hideExistingOnce = true
	env.store.findCalls = 0
	env.store.mu.Unlock()

	replay, err := logic.SendMessage(singleTextRequest("cmid-race", "hello"))
	if err != nil {
		t.Fatalf("race replay: %v", err)
	}
	if !replay.GetDeduplicated() || replay.GetMessage().GetSeq() != first.GetMessage().GetSeq() {
		t.Fatalf("race replay = %+v, want deduplicated seq %d", replay.GetMessage(), first.GetMessage().GetSeq())
	}
}

// TestSendMessageGroupMembership checks the group write path: members are
// resolved through groups-rpc and a non-member is rejected before any write.
func TestSendMessageGroupMembership(t *testing.T) {
	env := newSendTestEnv(t, 64)
	env.svcCtx.Groups = fakeGroupMembers{members: []groupsrpc.GroupMemberInfo{
		{UserID: "usr_alice", State: "active"},
		{UserID: "usr_bob", State: "active"},
		{UserID: "usr_carol", State: "left"},
	}}
	logic := NewSendMessageLogic(context.Background(), env.svcCtx)

	resp, err := logic.SendMessage(&msg.SendMessageRequest{
		SenderId:    "usr_alice",
		GroupId:     "grp_1",
		ChatType:    "group",
		ClientMsgId: "cmid-group-1",
		ContentType: "text",
		Content:     "hi group",
	})
	if err != nil {
		t.Fatalf("group send: %v", err)
	}
	if resp.GetMessage().GetConversationId() != "group:grp_1" || resp.GetMessage().GetSeq() != 1 {
		t.Fatalf("group ack = %+v", resp.GetMessage())
	}
	events := env.waitForDeliveries(t, 1)
	want := []string{"usr_alice", "usr_bob"}
	if got := events[0].recipientIDs; len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("group recipients = %v, want %v", got, want)
	}

	// Non-member: rejected before the transaction.
	before := env.store.inserts
	_, err = logic.SendMessage(&msg.SendMessageRequest{
		SenderId:    "usr_mallory",
		GroupId:     "grp_1",
		ChatType:    "group",
		ClientMsgId: "cmid-group-2",
		ContentType: "text",
		Content:     "intruder",
	})
	if err == nil {
		t.Fatal("expected non-member send to fail")
	}
	if st, _ := status.FromError(err); st.Code() != codes.PermissionDenied {
		t.Fatalf("code = %v, want PermissionDenied", st.Code())
	}
	env.store.mu.Lock()
	after := env.store.inserts
	env.store.mu.Unlock()
	if after != before {
		t.Fatalf("non-member send wrote %d rows", after-before)
	}
}

// TestSendMessageBackpressureRejectsBeforeWrite is the admission contract: at
// >=90% pipeline depth the send returns 503 and nothing is persisted.
func TestSendMessageBackpressureRejectsBeforeWrite(t *testing.T) {
	store := newSendTestStore()
	pusher := &fakePusher{}
	pipe, err := pipeline.New(pipeline.Config{Buffer: 10, Workers: 1, EnqueueTimeout: 10 * time.Millisecond}, pusher, nil)
	if err != nil {
		t.Fatalf("build pipeline: %v", err)
	}
	// Deliberately NOT started: filling the admission queue keeps it full.
	t.Cleanup(func() { _ = pipe.Close(context.Background()) })
	for i := 0; i < 9; i++ {
		if err := pipe.Enqueue(context.Background(), pipeline.Event{ConversationID: "single:x:y", Payload: []byte("x")}); err != nil {
			t.Fatalf("prime pipeline: %v", err)
		}
	}
	svcCtx := &svc.ServiceContext{
		Messages: sendFakeMessages{store: store},
		Threads:  sendFakeThreads{store: store},
		States:   sendFakeStates{store: store},
		MsgIDGen: mustTestMsgIDGen(t),
		Pipeline: pipe,
		Friends:  &fakeFriendshipChecker{friends: true},
	}

	_, err = NewSendMessageLogic(context.Background(), svcCtx).SendMessage(singleTextRequest("cmid-saturated", "hello"))
	if err == nil {
		t.Fatal("expected 503 when the pipeline is saturated")
	}
	if st, _ := status.FromError(err); st.Code() != codes.Unavailable {
		t.Fatalf("code = %v, want Unavailable (503 SERVICE_UNAVAILABLE)", st.Code())
	}
	store.mu.Lock()
	inserts := store.inserts
	store.mu.Unlock()
	if inserts != 0 {
		t.Fatalf("saturated send wrote %d rows; backpressure must reject before the transaction", inserts)
	}
}

// TestSendMessageDroppedDeliveryStillAcksSuccess: once durable, a failed enqueue
// (timeout or shutdown) must not turn the ACK into an error — the client recovers
// by pulling. The pipeline-level timeout/drop path is covered in the pipeline
// package; here we exercise a deterministic dropped enqueue (closed pipeline).
func TestSendMessageDroppedDeliveryStillAcksSuccess(t *testing.T) {
	store := newSendTestStore()
	pusher := &fakePusher{}
	pipe, err := pipeline.New(pipeline.Config{Buffer: 2, Workers: 1, EnqueueTimeout: 10 * time.Millisecond}, pusher, nil)
	if err != nil {
		t.Fatalf("build pipeline: %v", err)
	}
	// A closed pipeline admits no more events: the committed message's delivery
	// event is dropped, but the send still succeeds (message is durable).
	if err := pipe.Close(context.Background()); err != nil {
		t.Fatalf("close pipeline: %v", err)
	}
	messages := sendFakeMessages{store: store}
	threads := sendFakeThreads{store: store}
	svcCtx := &svc.ServiceContext{
		Messages:     messages,
		Threads:      threads,
		States:       sendFakeStates{store: store},
		MsgIDGen:     mustTestMsgIDGen(t),
		Pipeline:     pipe,
		StateApplier: stateapply.New(messages, threads, sendFakeStates{store: store}),
		WriteBatcher: mustTestWriteBatcher(t, messages, threads),
		Friends:      &fakeFriendshipChecker{friends: true},
	}

	resp, err := NewSendMessageLogic(context.Background(), svcCtx).SendMessage(singleTextRequest("cmid-drop", "hello"))
	if err != nil {
		t.Fatalf("SendMessage must succeed once persisted, got %v", err)
	}
	if resp.GetMessage().GetSeq() != 1 {
		t.Fatalf("ACK seq = %d, want 1", resp.GetMessage().GetSeq())
	}
	store.mu.Lock()
	inserts := store.inserts
	store.mu.Unlock()
	if inserts != 1 {
		t.Fatalf("inserts = %d, want 1 (message must stay durable)", inserts)
	}
}

// TestSendMessageWithoutPipelineFailsLoud guards against a partially constructed
// service context silently accepting writes that nobody would deliver.
func TestSendMessageWithoutPipelineFailsLoud(t *testing.T) {
	store := newSendTestStore()
	svcCtx := &svc.ServiceContext{
		Messages: sendFakeMessages{store: store},
		Threads:  sendFakeThreads{store: store},
		States:   sendFakeStates{store: store},
		MsgIDGen: mustTestMsgIDGen(t),
		Friends:  &fakeFriendshipChecker{friends: true},
	}
	if _, err := NewSendMessageLogic(context.Background(), svcCtx).SendMessage(singleTextRequest("cmid-nopipe", "hello")); err == nil {
		t.Fatal("expected explicit failure without a delivery pipeline")
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	if store.inserts != 0 {
		t.Fatal("send without pipeline must not write")
	}
}

type fakeGroupMembers struct {
	members []groupsrpc.GroupMemberInfo
	err     error
}

func (f fakeGroupMembers) ListMembers(_ context.Context, req groupsrpc.ListMembersRequest) (groupsrpc.ListMembersResponse, error) {
	if f.err != nil {
		return groupsrpc.ListMembersResponse{}, f.err
	}
	return groupsrpc.ListMembersResponse{GroupID: req.GroupID, Members: f.members}, nil
}

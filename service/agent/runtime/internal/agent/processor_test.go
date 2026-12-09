package agent

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/wujunhui99/agents_im/service/agent/runtime/internal/engine"
	"github.com/wujunhui99/agents_im/service/agent/runtime/internal/llm"
)

type fakeStore struct {
	profile       AgentProfile
	pending       []PendingConversation
	inbound       []InboundMessage
	history       []InboundMessage
	existingRun   *Run
	createRunOK   bool
	advanced      []int64
	running       *Run
	succeeded     *Run
	failed        string
	hasReply      bool
	triggerOwner  string
	creditOwner   string
	creditOwnerID string
	staleRuns     []Run
}

func (f *fakeStore) Agent(context.Context, string) (AgentProfile, error) {
	if f.profile.AccountID == "" {
		return AgentProfile{}, errors.New("no profile")
	}
	return f.profile, nil
}
func (f *fakeStore) PendingConversations(context.Context, string, int) ([]PendingConversation, error) {
	return f.pending, nil
}
func (f *fakeStore) MessagesAfter(context.Context, string, int64, int64) ([]InboundMessage, error) {
	return f.inbound, nil
}
func (f *fakeStore) RecentMessages(context.Context, string, int64, int) ([]InboundMessage, error) {
	return f.history, nil
}
func (f *fakeStore) AdvanceState(_ context.Context, _ string, _ string, seq int64) error {
	f.advanced = append(f.advanced, seq)
	return nil
}
func (f *fakeStore) CreateRun(context.Context, Run) (bool, error) { return f.createRunOK, nil }
func (f *fakeStore) GetRunByIdempotencyKey(context.Context, string) (Run, error) {
	if f.existingRun == nil {
		return Run{}, errors.New("not found")
	}
	return *f.existingRun, nil
}
func (f *fakeStore) MarkRunRunning(_ context.Context, runID, provider, model string, reserved int64) error {
	f.running = &Run{RunID: runID, Provider: provider, Model: model, CreditReserved: reserved}
	return nil
}
func (f *fakeStore) MarkRunSucceeded(_ context.Context, runID, provider string, prompt, completion, cached int, charged int64, replyID string) error {
	f.succeeded = &Run{RunID: runID, Provider: provider, PromptTokens: prompt, CompletionTokens: completion, CachedTokens: cached, CreditCharged: charged, ReplyMessageID: replyID}
	return nil
}
func (f *fakeStore) MarkRunFailed(_ context.Context, runID, errorText string) error {
	f.failed = errorText
	return nil
}
func (f *fakeStore) StaleRuns(context.Context, time.Time) ([]Run, error)  { return f.staleRuns, nil }
func (f *fakeStore) HasReplyForRun(context.Context, string) (bool, error) { return f.hasReply, nil }
func (f *fakeStore) RunTriggerSender(context.Context, string) (string, error) {
	return f.triggerOwner, nil
}
func (f *fakeStore) CreditOwner(context.Context, string) (string, string, error) {
	return "user", f.creditOwnerID, nil
}
func (f *fakeStore) Ping(context.Context) error { return nil }

type fakeCredit struct {
	reserved   []string
	extra      []string
	refunded   []string
	reserveErr error
	refundErr  error
}

func (f *fakeCredit) Reserve(_ context.Context, _, _, runID, amount string) error {
	if f.reserveErr != nil {
		return f.reserveErr
	}
	f.reserved = append(f.reserved, runID+"="+amount)
	return nil
}
func (f *fakeCredit) ChargeExtra(_ context.Context, _, _, runID, amount string) error {
	f.extra = append(f.extra, runID+"="+amount)
	return nil
}
func (f *fakeCredit) Refund(_ context.Context, _, _, runID, amount, _ string) error {
	if f.refundErr != nil {
		return f.refundErr
	}
	f.refunded = append(f.refunded, runID+"="+amount)
	return nil
}

type fakeEngine struct {
	response engine.Response
	err      error
	calls    int
}

func (f *fakeEngine) Generate(context.Context, engine.Request) (engine.Response, error) {
	f.calls++
	return f.response, f.err
}

type fakeSender struct {
	replies []Reply
	id      string
	err     error
}

func (f *fakeSender) SendReply(_ context.Context, reply Reply) (string, error) {
	if f.err != nil {
		return "", f.err
	}
	f.replies = append(f.replies, reply)
	return f.id, nil
}

func newTestProcessor(t *testing.T, st *fakeStore, credit *fakeCredit, eng *fakeEngine, sender *fakeSender) *Processor {
	t.Helper()
	processor, err := NewProcessor(ProcessorConfig{
		AgentID:           "1002",
		ReserveAmount:     "5.0000",
		PricePer1KPrompt:  "0.5000",
		PricePer1KComp:    "1.5000",
		MaxRecentMessages: 10,
		MaxContextChars:   4000,
		DefaultProvider:   "mock",
		MaxReplyRunes:     1000,
		ReplyTimeout:      5 * time.Second,
		StaleRunAfter:     time.Minute,
	}, st, credit, eng, sender, nil)
	if err != nil {
		t.Fatalf("NewProcessor: %v", err)
	}
	return processor
}

func happyStore() *fakeStore {
	return &fakeStore{
		profile:       AgentProfile{AccountID: "1002", PublicID: "agt_x", DisplayName: "AI", Status: "active", ModelName: "mock-chat"},
		inbound:       []InboundMessage{{InternalID: "900", PublicID: "msg_x", Seq: 2, SenderID: "1001", SenderAccountType: 1, Text: "你好"}},
		history:       []InboundMessage{{InternalID: "900", PublicID: "msg_x", Seq: 2, SenderID: "1001", SenderAccountType: 1, Text: "你好"}},
		createRunOK:   true,
		creditOwnerID: "hum_1001",
	}
}

func TestProcessConversationHappyPathSettlesAndReplies(t *testing.T) {
	st := happyStore()
	credit := &fakeCredit{}
	eng := &fakeEngine{response: engine.Response{
		Text:  "你好，我是 AI",
		Usage: llm.Usage{PromptTokens: 100, CompletionTokens: 50, CachedTokens: 20},
	}}
	sender := &fakeSender{id: "msg_reply"}
	processor := newTestProcessor(t, st, credit, eng, sender)

	pending := PendingConversation{ConversationID: "single:1001:1002", LastSeenSeq: 1, MaxSeq: 2}
	if err := processor.ProcessConversation(context.Background(), pending); err != nil {
		t.Fatalf("ProcessConversation: %v", err)
	}
	if len(credit.reserved) != 1 || len(credit.refunded) != 1 {
		t.Fatalf("credit reserve=%v refund=%v", credit.reserved, credit.refunded)
	}
	// 100 prompt tokens * 0.5/1K + 50 completion * 1.5/1K = 0.1250 credits.
	if st.succeeded == nil || st.succeeded.CreditCharged != 1250 {
		t.Fatalf("succeeded = %+v, want charged 1250", st.succeeded)
	}
	if st.succeeded.Provider != "mock" || st.succeeded.CachedTokens != 20 {
		t.Fatalf("succeeded provider/cached = %+v, want mock/20", st.succeeded)
	}
	if len(sender.replies) != 1 || sender.replies[0].ReceiverID != "1001" || sender.replies[0].Text != "你好，我是 AI" {
		t.Fatalf("replies = %+v", sender.replies)
	}
	if len(st.advanced) != 1 || st.advanced[0] != 2 {
		t.Fatalf("advanced = %v, want [2]", st.advanced)
	}
	if st.failed != "" {
		t.Fatalf("unexpected failure: %s", st.failed)
	}
}

func TestProcessConversationRefundsOnModelFailure(t *testing.T) {
	st := happyStore()
	credit := &fakeCredit{}
	eng := &fakeEngine{err: errors.New("provider down")}
	sender := &fakeSender{id: "unused"}
	processor := newTestProcessor(t, st, credit, eng, sender)

	err := processor.ProcessConversation(context.Background(), PendingConversation{ConversationID: "single:1001:1002", LastSeenSeq: 1, MaxSeq: 2})
	if err == nil {
		t.Fatal("expected model failure")
	}
	if len(credit.reserved) != 1 || len(credit.refunded) != 1 || !strings.HasSuffix(credit.refunded[0], "=5.0000") {
		t.Fatalf("reserve=%v refund=%v, want full refund", credit.reserved, credit.refunded)
	}
	if st.failed == "" {
		t.Fatal("run must be marked failed")
	}
	if len(sender.replies) != 0 {
		t.Fatalf("no reply expected, got %+v", sender.replies)
	}
	if len(st.advanced) != 1 || st.advanced[0] != 2 {
		t.Fatalf("cursor must advance past the failed message: %v", st.advanced)
	}
}

func TestProcessConversationRefundsWhenSendFails(t *testing.T) {
	st := happyStore()
	credit := &fakeCredit{}
	eng := &fakeEngine{response: engine.Response{Text: "hello"}}
	sender := &fakeSender{err: errors.New("msg-rpc down")}
	processor := newTestProcessor(t, st, credit, eng, sender)

	if err := processor.ProcessConversation(context.Background(), PendingConversation{ConversationID: "single:1001:1002", LastSeenSeq: 1, MaxSeq: 2}); err == nil {
		t.Fatal("expected send failure")
	}
	if len(credit.refunded) != 1 {
		t.Fatalf("refund = %v, want one full refund", credit.refunded)
	}
	if st.succeeded != nil {
		t.Fatalf("run must not be marked succeeded: %+v", st.succeeded)
	}
}

func TestProcessConversationSkipsDuplicateCompletedRun(t *testing.T) {
	st := happyStore()
	st.createRunOK = false
	st.existingRun = &Run{RunID: "run_old", Status: RunStatusSucceeded}
	credit := &fakeCredit{}
	eng := &fakeEngine{}
	sender := &fakeSender{}
	processor := newTestProcessor(t, st, credit, eng, sender)

	if err := processor.ProcessConversation(context.Background(), PendingConversation{ConversationID: "single:1001:1002", LastSeenSeq: 1, MaxSeq: 2}); err != nil {
		t.Fatalf("ProcessConversation: %v", err)
	}
	if eng.calls != 0 || len(credit.reserved) != 0 || len(sender.replies) != 0 {
		t.Fatalf("duplicate run must not call model/credit/sender: engine=%d credit=%v replies=%v", eng.calls, credit.reserved, sender.replies)
	}
	if len(st.advanced) != 1 || st.advanced[0] != 2 {
		t.Fatalf("duplicate completed run must advance cursor: %v", st.advanced)
	}
}

func TestProcessConversationLeavesInFlightDuplicateUntouched(t *testing.T) {
	st := happyStore()
	st.createRunOK = false
	st.existingRun = &Run{RunID: "run_live", Status: RunStatusRunning}
	credit := &fakeCredit{}
	eng := &fakeEngine{}
	sender := &fakeSender{}
	processor := newTestProcessor(t, st, credit, eng, sender)

	if err := processor.ProcessConversation(context.Background(), PendingConversation{ConversationID: "single:1001:1002", LastSeenSeq: 1, MaxSeq: 2}); err != nil {
		t.Fatalf("ProcessConversation: %v", err)
	}
	if len(st.advanced) != 0 {
		t.Fatalf("in-flight run must not advance cursor: %v", st.advanced)
	}
	if eng.calls != 0 {
		t.Fatal("in-flight run must not call model")
	}
}

func TestProcessConversationFailsWhenReserveRejected(t *testing.T) {
	st := happyStore()
	credit := &fakeCredit{reserveErr: errors.New("insufficient credit")}
	eng := &fakeEngine{}
	sender := &fakeSender{}
	processor := newTestProcessor(t, st, credit, eng, sender)

	if err := processor.ProcessConversation(context.Background(), PendingConversation{ConversationID: "single:1001:1002", LastSeenSeq: 1, MaxSeq: 2}); err == nil {
		t.Fatal("expected reserve failure")
	}
	if eng.calls != 0 || len(sender.replies) != 0 {
		t.Fatal("no model/reply after failed reservation")
	}
	if len(credit.refunded) != 0 {
		t.Fatalf("nothing was reserved, refund must not run: %v", credit.refunded)
	}
	if st.failed == "" || len(st.advanced) != 1 {
		t.Fatalf("run must fail and advance: failed=%q advanced=%v", st.failed, st.advanced)
	}
}

func TestProcessConversationIgnoresAgentMessages(t *testing.T) {
	st := happyStore()
	st.inbound = []InboundMessage{{InternalID: "900", Seq: 2, SenderID: "1003", SenderAccountType: 2, Text: "agent to agent"}}
	credit := &fakeCredit{}
	eng := &fakeEngine{}
	sender := &fakeSender{}
	processor := newTestProcessor(t, st, credit, eng, sender)

	if err := processor.ProcessConversation(context.Background(), PendingConversation{ConversationID: "single:1001:1002", LastSeenSeq: 1, MaxSeq: 2}); err != nil {
		t.Fatalf("ProcessConversation: %v", err)
	}
	if eng.calls != 0 || len(st.advanced) != 1 {
		t.Fatalf("agent-origin message must be skipped and advance: engine=%d advanced=%v", eng.calls, st.advanced)
	}
}

package command_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/wujunhui99/agents_im/service/messages/internal/application/command"
	"github.com/wujunhui99/agents_im/service/messages/internal/application/port"
	domainerrors "github.com/wujunhui99/agents_im/service/messages/internal/domain/errors"
	domainmodel "github.com/wujunhui99/agents_im/service/messages/internal/domain/model"
	"github.com/wujunhui99/agents_im/service/messages/internal/domain/repository"
)

type sendEnv struct {
	handler   *command.SendMessageHandler
	messages  *fakeMessages
	projector *fakeProjector
	delivery  *fakeDelivery
	admission *fakeAdmission
}

func newSendEnv(t *testing.T) *sendEnv {
	t.Helper()
	env := &sendEnv{
		messages:  newFakeMessages(),
		projector: &fakeProjector{},
		delivery:  &fakeDelivery{},
		admission: &fakeAdmission{},
	}
	env.handler = command.NewSendMessageHandler(command.SendMessageDeps{
		Clock:     fakeClock{now: time.UnixMilli(1700000000000).UTC()},
		IDs:       &fakeIDs{},
		Messages:  env.messages,
		Admission: env.admission,
		Projector: env.projector,
		Delivery:  env.delivery,
	})
	return env
}

func singleSend(clientMsgID, content string) command.SendMessage {
	return command.SendMessage{
		SenderID:    "usr_alice",
		ReceiverID:  "usr_bob",
		ChatType:    "single",
		ClientMsgID: clientMsgID,
		ContentType: "text",
		Content:     content,
	}
}

func TestSendMessageAssignsContiguousSeqAndFansOut(t *testing.T) {
	env := newSendEnv(t)

	first, err := env.handler.Handle(context.Background(), singleSend("cmid-1", "hello"))
	if err != nil {
		t.Fatalf("first send: %v", err)
	}
	second, err := env.handler.Handle(context.Background(), singleSend("cmid-2", "world"))
	if err != nil {
		t.Fatalf("second send: %v", err)
	}

	if first.Deduplicated || second.Deduplicated {
		t.Fatal("fresh sends must not be deduplicated")
	}
	if first.Message.Seq != 1 || second.Message.Seq != 2 {
		t.Fatalf("seqs = %d,%d, want 1,2 (contiguous)", first.Message.Seq, second.Message.Seq)
	}
	if got := first.Message.ConversationID.String(); got != "single:usr_alice:usr_bob" {
		t.Fatalf("conversation id = %q", got)
	}
	if first.Message.PayloadHash == "" {
		t.Fatal("stored message must carry its idempotency hash")
	}
	if len(first.Message.Participants) != 2 {
		t.Fatalf("participants = %v", first.Message.Participants)
	}
	visible := first.Message.VisibleUserIDs()
	if len(visible) != 2 || visible[0] != "usr_alice" || visible[1] != "usr_bob" {
		t.Fatalf("visible users = %v", visible)
	}

	if len(env.projector.messages) != 2 {
		t.Fatalf("state projections = %d, want 2", len(env.projector.messages))
	}
	if len(env.delivery.messages) != 2 {
		t.Fatalf("deliveries = %d, want 2", len(env.delivery.messages))
	}
	if env.messages.appendCount() != 2 {
		t.Fatalf("appends = %d, want 2", env.messages.appendCount())
	}
}

// TestSendMessageIdempotentReplayReturnsOriginalSeq pins the replay contract: the
// ACK is the original seq, nothing new is written, delivery is not repeated, but
// the derived state is replayed (self-heal).
func TestSendMessageIdempotentReplayReturnsOriginalSeq(t *testing.T) {
	env := newSendEnv(t)

	first, err := env.handler.Handle(context.Background(), singleSend("cmid-1", "hello"))
	if err != nil {
		t.Fatalf("first send: %v", err)
	}
	replay, err := env.handler.Handle(context.Background(), singleSend("cmid-1", "hello"))
	if err != nil {
		t.Fatalf("replay: %v", err)
	}
	if !replay.Deduplicated {
		t.Fatal("replay must be marked deduplicated")
	}
	if replay.Message.Seq != first.Message.Seq {
		t.Fatalf("replay seq = %d, want original %d", replay.Message.Seq, first.Message.Seq)
	}
	// The replay must be the ORIGINAL snapshot (B2): same ids and timestamps,
	// only Deduplicated differs.
	if replay.Message.ID != first.Message.ID || replay.Message.PublicID != first.Message.PublicID {
		t.Fatalf("replay ids = %d/%s, want %d/%s", replay.Message.ID.Int64(), replay.Message.PublicID, first.Message.ID.Int64(), first.Message.PublicID)
	}
	if !replay.Message.SendTime().Equal(first.Message.SendTime()) {
		t.Fatalf("replay send_time = %s, want original %s", replay.Message.SendTime(), first.Message.SendTime())
	}
	if !replay.Message.ServerReceivedAt.Equal(first.Message.ServerReceivedAt) {
		t.Fatalf("replay created_at = %s, want original %s", replay.Message.ServerReceivedAt, first.Message.ServerReceivedAt)
	}
	if replay.Message.Content.Raw() != first.Message.Content.Raw() || replay.Message.ClientMsgID != first.Message.ClientMsgID {
		t.Fatalf("replay payload differs from the original")
	}
	if env.messages.appendCount() != 1 {
		t.Fatalf("appends = %d, want 1 (no second row)", env.messages.appendCount())
	}
	if len(env.delivery.messages) != 1 {
		t.Fatalf("deliveries = %d, want 1 (replay must not push twice)", len(env.delivery.messages))
	}
	if len(env.projector.messages) != 2 {
		t.Fatalf("state projections = %d, want 2 (replay heals state)", len(env.projector.messages))
	}
}

// TestSendMessageIdempotencyConflict proves the error mapping: same key,
// different payload -> AlreadyExists (transport ALREADY_EXISTS).
func TestSendMessageIdempotencyConflict(t *testing.T) {
	env := newSendEnv(t)
	if _, err := env.handler.Handle(context.Background(), singleSend("cmid-1", "hello")); err != nil {
		t.Fatalf("first send: %v", err)
	}
	_, err := env.handler.Handle(context.Background(), singleSend("cmid-1", "different"))
	if err == nil {
		t.Fatal("expected an idempotency conflict")
	}
	if !errors.Is(err, domainerrors.ErrIdempotentConflict) {
		t.Fatalf("err = %v, want ErrIdempotentConflict", err)
	}
	if got := domainerrors.CodeOf(err); got != domainerrors.CodeAlreadyExists {
		t.Fatalf("code = %v, want already_exists", got)
	}
	if len(env.delivery.messages) != 1 {
		t.Fatalf("conflict must not push, deliveries = %d", len(env.delivery.messages))
	}
}

func TestSendMessageAdmissionFailures(t *testing.T) {
	env := newSendEnv(t)
	env.admission.err = domainerrors.Unavailable("message pipeline is saturated, retry later")

	_, err := env.handler.Handle(context.Background(), singleSend("cmid-1", "hello"))
	if err == nil || domainerrors.CodeOf(err) != domainerrors.CodeUnavailable {
		t.Fatalf("err = %v, want unavailable", err)
	}
	if err.Error() != "message pipeline is saturated, retry later" {
		t.Fatalf("message = %q", err.Error())
	}
	if env.messages.appendCount() != 0 {
		t.Fatal("saturated send must not write")
	}

	// A missing admission port fails loudly instead of writing un-deliverable rows.
	noAdmission := command.NewSendMessageHandler(command.SendMessageDeps{Messages: env.messages})
	_, err = noAdmission.Handle(context.Background(), singleSend("cmid-2", "hello"))
	if err == nil || err.Error() != "messages pipeline is not configured" {
		t.Fatalf("err = %v, want the pipeline-not-configured contract message", err)
	}
}

func TestSendMessageRejectsInvalidInputBeforeWriting(t *testing.T) {
	env := newSendEnv(t)
	cases := []struct {
		name   string
		mutate func(*command.SendMessage)
		want   string
	}{
		{name: "empty content", mutate: func(cmd *command.SendMessage) { cmd.Content = "  " }, want: "content is required"},
		{name: "missing sender", mutate: func(cmd *command.SendMessage) { cmd.SenderID = " " }, want: "sender_id is required"},
		{name: "missing client msg id", mutate: func(cmd *command.SendMessage) { cmd.ClientMsgID = "" }, want: "client_msg_id is required"},
		{name: "bad chat type", mutate: func(cmd *command.SendMessage) { cmd.ChatType = "channel" }, want: "chat_type must be single or group"},
		{name: "single to self", mutate: func(cmd *command.SendMessage) { cmd.ReceiverID = "usr_alice" }, want: "sender_id and receiver_id must be different"},
		{name: "group without members", mutate: func(cmd *command.SendMessage) {
			cmd.ChatType = "group"
			cmd.ReceiverID = ""
			cmd.GroupID = "grp_1"
		}, want: "sender is not a group member"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			cmd := singleSend("cmid-invalid", "hello")
			testCase.mutate(&cmd)
			_, err := env.handler.Handle(context.Background(), cmd)
			if err == nil || err.Error() != testCase.want {
				t.Fatalf("err = %v, want %q", err, testCase.want)
			}
			if got := domainerrors.CodeOf(err); got != domainerrors.CodeInvalidArgument && got != domainerrors.CodeForbidden {
				t.Fatalf("code = %v, want invalid_argument/forbidden", got)
			}
		})
	}
	if env.messages.appendCount() != 0 {
		t.Fatalf("invalid sends wrote %d rows", env.messages.appendCount())
	}
}

func TestSendMessageGroupFanOutUsesProvidedMembers(t *testing.T) {
	env := newSendEnv(t)
	cmd := command.SendMessage{
		SenderID:           "usr_alice",
		GroupID:            "grp_1",
		ChatType:           "group",
		ClientMsgID:        "cmid-group",
		ContentType:        "text",
		Content:            "hi group",
		ParticipantUserIDs: []string{"usr_bob", "usr_alice"},
	}
	result, err := env.handler.Handle(context.Background(), cmd)
	if err != nil {
		t.Fatalf("group send: %v", err)
	}
	if got := result.Message.ConversationID.String(); got != "group:grp_1" {
		t.Fatalf("conversation id = %q", got)
	}
	visible := result.Message.VisibleUserIDs()
	if len(visible) != 2 || visible[0] != "usr_alice" || visible[1] != "usr_bob" {
		t.Fatalf("visible users = %v", visible)
	}
	if len(env.delivery.messages) != 1 {
		t.Fatalf("deliveries = %d, want 1", len(env.delivery.messages))
	}
}

func TestSendMessagePropagatesPortFailures(t *testing.T) {
	env := newSendEnv(t)
	env.handler = command.NewSendMessageHandler(command.SendMessageDeps{
		Messages:  env.messages,
		Admission: &fakeAdmission{},
		IDs:       &fakeIDs{err: domainerrors.Internal("id generator down")},
	})
	_, err := env.handler.Handle(context.Background(), singleSend("cmid-1", "hello"))
	if err == nil || err.Error() != "id generator down" {
		t.Fatalf("err = %v", err)
	}

	env.handler = command.NewSendMessageHandler(command.SendMessageDeps{
		Messages:  &failingAppendMessages{fakeMessages: env.messages},
		Admission: &fakeAdmission{},
		IDs:       &fakeIDs{},
	})
	_, err = env.handler.Handle(context.Background(), singleSend("cmid-2", "hello"))
	if err == nil || domainerrors.CodeOf(err) != domainerrors.CodeInternal {
		t.Fatalf("append failure err = %v, want internal", err)
	}
}

// failingAppendMessages injects an infrastructure failure on Append.
type failingAppendMessages struct{ *fakeMessages }

func (f *failingAppendMessages) Append(context.Context, *domainmodel.Message, domainmodel.Conversation) (repository.AppendResult, error) {
	return repository.AppendResult{}, domainerrors.InternalWithCause(errUnavailable)
}

var _ port.StateProjector = (*fakeProjector)(nil)

// newAsyncSendEnv builds a handler whose optional async writer is enabled: sends
// must validate, allocate the server id and enqueue, but never touch storage.
func newAsyncSendEnv(t *testing.T) (*sendEnv, *fakeAsync) {
	t.Helper()
	env := &sendEnv{
		messages:  newFakeMessages(),
		projector: &fakeProjector{},
		delivery:  &fakeDelivery{},
		admission: &fakeAdmission{},
	}
	async := &fakeAsync{}
	env.handler = command.NewSendMessageHandler(command.SendMessageDeps{
		Clock:     fakeClock{now: time.UnixMilli(1700000000000).UTC()},
		IDs:       &fakeIDs{},
		Messages:  env.messages,
		Admission: env.admission,
		Projector: env.projector,
		Delivery:  env.delivery,
		Async:     async,
	})
	return env, async
}

// TestAsyncSendAcksWithoutPersisting pins the seq-less ACK contract: the message
// is validated and carries a server_message_id/send_time, seq is 0, and nothing
// is stored, projected or pushed on the produce path.
func TestAsyncSendAcksWithoutPersisting(t *testing.T) {
	env, async := newAsyncSendEnv(t)

	result, err := env.handler.Handle(context.Background(), singleSend("cmid-async-1", "hello"))
	if err != nil {
		t.Fatalf("async send: %v", err)
	}
	if !result.Enqueued {
		t.Fatal("async result must report Enqueued")
	}
	if result.Deduplicated {
		t.Fatal("first async send must not be deduplicated")
	}
	if result.Message.Seq != 0 {
		t.Fatalf("seq = %d, want 0 (assigned by the consumer)", result.Message.Seq.Int64())
	}
	if result.Message.ID <= 0 {
		t.Fatalf("server message id = %d, want a generated id", result.Message.ID.Int64())
	}
	if got := result.Message.ServerReceivedAt; !got.Equal(time.UnixMilli(1700000000000).UTC()) {
		t.Fatalf("created_at = %s, want the send time", got)
	}
	if len(async.messages) != 1 || async.messages[0].ID != result.Message.ID {
		t.Fatalf("enqueued messages = %d, want the ACKed message", len(async.messages))
	}
	if env.messages.appendCount() != 0 {
		t.Fatalf("appends = %d, want 0 on the produce path", env.messages.appendCount())
	}
	if len(env.projector.messages) != 0 || len(env.delivery.messages) != 0 {
		t.Fatal("produce must not project state or push")
	}
}

// TestAsyncSendRejectsBackpressureAndDedupe: a saturated queue surfaces the
// producer's error unchanged (mapped to 503 by the gRPC adapter), a replay is
// acknowledged as deduplicated.
func TestAsyncSendRejectsBackpressureAndDedupe(t *testing.T) {
	env, async := newAsyncSendEnv(t)
	async.err = domainerrors.Unavailable("message backlog is full, retry later")

	_, err := env.handler.Handle(context.Background(), singleSend("cmid-full", "hello"))
	if domainerrors.CodeOf(err) != domainerrors.CodeUnavailable {
		t.Fatalf("err = %v, want Unavailable", err)
	}
	if env.messages.appendCount() != 0 {
		t.Fatal("a rejected enqueue must not persist")
	}

	async.err = nil
	async.deduplicated = true
	async.existingID = 424242
	result, err := env.handler.Handle(context.Background(), singleSend("cmid-full", "hello"))
	if err != nil {
		t.Fatalf("deduplicated send: %v", err)
	}
	if !result.Deduplicated {
		t.Fatal("producer dedupe must be surfaced as Deduplicated")
	}
	if result.Message.ID != 424242 {
		t.Fatalf("deduplicated ACK server_msg_id = %d, want the original 424242", result.Message.ID.Int64())
	}
}

// TestAsyncSendRetryReturnsOriginalSnapshot is the B2 regression: a deduplicated
// async send must answer with the first ACK's message (send_time/created_at
// included), not the retry instant.
func TestAsyncSendRetryReturnsOriginalSnapshot(t *testing.T) {
	env, async := newAsyncSendEnv(t)

	first, err := env.handler.Handle(context.Background(), singleSend("cmid-async-replay", "hello"))
	if err != nil {
		t.Fatalf("first async send: %v", err)
	}
	original := *first.Message
	// The retry happens later: a different clock instant and a fresh id would
	// leak into the ACK without the producer snapshot.
	async.deduplicated = true
	async.existingID = original.ID
	async.snapshot = &original

	retry, err := env.handler.Handle(context.Background(), singleSend("cmid-async-replay", "hello"))
	if err != nil {
		t.Fatalf("retry async send: %v", err)
	}
	if !retry.Deduplicated {
		t.Fatal("retry must be reported as deduplicated")
	}
	if retry.Message.ID != original.ID {
		t.Fatalf("retry server_msg_id = %d, want original %d", retry.Message.ID.Int64(), original.ID.Int64())
	}
	if !retry.Message.ServerReceivedAt.Equal(original.ServerReceivedAt) {
		t.Fatalf("retry created_at = %s, want original %s", retry.Message.ServerReceivedAt, original.ServerReceivedAt)
	}
	if !retry.Message.SendTime().Equal(original.SendTime()) {
		t.Fatalf("retry send_time = %s, want original %s", retry.Message.SendTime(), original.SendTime())
	}
	if retry.Message.Content.Raw() != original.Content.Raw() || retry.Message.ClientMsgID != original.ClientMsgID {
		t.Fatalf("retry payload differs from the original: %+v", retry.Message)
	}
}

// TestPersistBatchAssignsOrderedSeqsAndPushesSender exercises the consumer's
// batch primitive: one conversation's ordered messages get contiguous seqs, the
// sender is in the push recipients, and a replayed batch writes nothing new.
func TestPersistBatchAssignsOrderedSeqsAndPushesSender(t *testing.T) {
	env, _ := newAsyncSendEnv(t)
	ctx := context.Background()

	prepared := make([]*domainmodel.Message, 0, 3)
	for i := 1; i <= 3; i++ {
		result, err := env.handler.Handle(ctx, singleSend("cmid-batch-"+string(rune('0'+i)), "hello"))
		if err != nil {
			t.Fatalf("prepare %d: %v", i, err)
		}
		prepared = append(prepared, result.Message)
	}

	results, err := env.handler.PersistBatch(ctx, prepared)
	if err != nil {
		t.Fatalf("persist batch: %v", err)
	}
	if len(results) != 3 {
		t.Fatalf("results = %d, want 3", len(results))
	}
	for i, result := range results {
		if want := domainmodel.Seq(i + 1); result.Message.Seq != want {
			t.Fatalf("result %d seq = %d, want %d", i, result.Message.Seq.Int64(), want)
		}
		if result.Deduplicated {
			t.Fatalf("fresh batch result %d deduplicated", i)
		}
	}
	if env.messages.appendCount() != 3 {
		t.Fatalf("appends = %d, want 3", env.messages.appendCount())
	}
	if len(env.delivery.messages) != 3 {
		t.Fatalf("deliveries = %d, want 3", len(env.delivery.messages))
	}
	for _, delivered := range env.delivery.messages {
		visible := delivered.VisibleUserIDs()
		if len(visible) != 2 || visible[0] != "usr_alice" || visible[1] != "usr_bob" {
			t.Fatalf("push recipients = %v, want sender + peer", visible)
		}
	}

	// At-least-once redelivery: the same batch is deduplicated, no new rows and
	// no repeated push (the state projection is replayed to self-heal).
	replayed, err := env.handler.PersistBatch(ctx, prepared)
	if err != nil {
		t.Fatalf("replay batch: %v", err)
	}
	for i, result := range replayed {
		if !result.Deduplicated {
			t.Fatalf("replay %d not deduplicated", i)
		}
		if result.Message.Seq != results[i].Message.Seq {
			t.Fatalf("replay %d seq = %d, want %d", i, result.Message.Seq.Int64(), results[i].Message.Seq.Int64())
		}
	}
	if env.messages.appendCount() != 3 {
		t.Fatalf("appends after replay = %d, want 3", env.messages.appendCount())
	}
	if len(env.delivery.messages) != 3 {
		t.Fatalf("deliveries after replay = %d, want no duplicate push", len(env.delivery.messages))
	}
	if len(env.projector.messages) != 6 {
		t.Fatalf("state projections = %d, want 6 (replay self-heals)", len(env.projector.messages))
	}
}

// TestPersistBatchRejectsCrossConversationBatches keeps the consumer's grouping
// invariant: one seq range belongs to one conversation.
func TestPersistBatchRejectsCrossConversationBatches(t *testing.T) {
	env, _ := newAsyncSendEnv(t)
	ctx := context.Background()

	first, err := env.handler.Handle(ctx, singleSend("cmid-a", "hello"))
	if err != nil {
		t.Fatalf("prepare first: %v", err)
	}
	second, err := env.handler.Handle(ctx, command.SendMessage{
		SenderID:    "usr_alice",
		ReceiverID:  "usr_carol",
		ChatType:    "single",
		ClientMsgID: "cmid-b",
		ContentType: "text",
		Content:     "hello",
	})
	if err != nil {
		t.Fatalf("prepare second: %v", err)
	}
	if _, err := env.handler.PersistBatch(ctx, []*domainmodel.Message{first.Message, second.Message}); err == nil {
		t.Fatal("cross-conversation batch must be rejected")
	}
}

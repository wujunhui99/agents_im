package command_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/wujunhui99/agents_im/service/msg/rpc/internal/application/command"
	"github.com/wujunhui99/agents_im/service/msg/rpc/internal/application/port"
	domainerrors "github.com/wujunhui99/agents_im/service/msg/rpc/internal/domain/errors"
	domainmodel "github.com/wujunhui99/agents_im/service/msg/rpc/internal/domain/model"
	"github.com/wujunhui99/agents_im/service/msg/rpc/internal/domain/repository"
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

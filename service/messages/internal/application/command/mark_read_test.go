package command_test

import (
	"context"
	"testing"

	"github.com/wujunhui99/agents_im/service/messages/internal/application/command"
	domainerrors "github.com/wujunhui99/agents_im/service/messages/internal/domain/errors"
	domainmodel "github.com/wujunhui99/agents_im/service/messages/internal/domain/model"
)

type markReadEnv struct {
	handler *command.MarkReadHandler
	states  *fakeStates
	uow     *fakeUnitOfWork
	access  *fakeAccess
}

func newMarkReadEnv(t *testing.T) *markReadEnv {
	t.Helper()
	states := &fakeStates{}
	uow := &fakeUnitOfWork{states: states}
	access := &fakeAccess{}
	env := &markReadEnv{states: states, uow: uow, access: access}
	env.handler = command.NewMarkReadHandler(command.MarkReadDeps{
		States:     states,
		UnitOfWork: uow,
		Access:     access,
	})
	return env
}

func markReadCmd(seq int64) command.MarkRead {
	return command.MarkRead{UserID: "usr_alice", ConversationID: "single:usr_alice:usr_bob", HasReadSeq: seq}
}

// TestMarkReadAdvancesAndClamps covers the watermark rules: advance, no-op,
// clamp to the visibility boundary and clamp-forward below the current read.
func TestMarkReadAdvancesAndClamps(t *testing.T) {
	cases := []struct {
		name       string
		progress   domainmodel.ReadProgress
		requested  int64
		wantSeq    int64
		wantUpdate bool
	}{
		{
			name:       "advance",
			progress:   domainmodel.ReadProgress{HasReadSeq: 3, MaxSeq: 10, VisibleStartSeq: 5},
			requested:  7,
			wantSeq:    7,
			wantUpdate: true,
		},
		{
			name:       "clamp to visible start",
			progress:   domainmodel.ReadProgress{HasReadSeq: 1, MaxSeq: 10, VisibleStartSeq: 5},
			requested:  2,
			wantSeq:    5,
			wantUpdate: true,
		},
		{
			name:       "clamped but covered",
			progress:   domainmodel.ReadProgress{HasReadSeq: 6, MaxSeq: 10, VisibleStartSeq: 5},
			requested:  2,
			wantSeq:    5,
			wantUpdate: false,
		},
		{
			name:       "already read",
			progress:   domainmodel.ReadProgress{HasReadSeq: 7, MaxSeq: 10, VisibleStartSeq: 0},
			requested:  7,
			wantSeq:    7,
			wantUpdate: false,
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			env := newMarkReadEnv(t)
			env.states.progress = testCase.progress
			env.states.state = domainmodel.ConversationState{
				ConversationID: mustParseConversation(t, "single:usr_alice:usr_bob"),
				MaxSeq:         testCase.progress.MaxSeq,
				HasReadSeq:     domainmodel.Seq(testCase.wantSeq),
				UnreadCount:    domainmodel.UnreadCount(testCase.progress.MaxSeq, domainmodel.Seq(testCase.wantSeq), testCase.progress.VisibleStartSeq),
			}

			result, err := env.handler.Handle(context.Background(), markReadCmd(testCase.requested))
			if err != nil {
				t.Fatalf("Handle: %v", err)
			}
			if env.states.advancedSeq.Int64() != testCase.wantSeq {
				t.Fatalf("advanced seq = %d, want %d", env.states.advancedSeq, testCase.wantSeq)
			}
			if result.Updated != testCase.wantUpdate {
				t.Fatalf("updated = %v, want %v", result.Updated, testCase.wantUpdate)
			}
			if result.State.HasReadSeq.Int64() != testCase.wantSeq {
				t.Fatalf("state read seq = %d, want %d", result.State.HasReadSeq, testCase.wantSeq)
			}
			if env.uow.calls != 1 {
				t.Fatalf("transaction calls = %d, want 1", env.uow.calls)
			}
			if env.states.repairCount() != 1 {
				t.Fatalf("repair calls = %d, want 1", env.states.repairCount())
			}
			if len(env.access.asked) != 1 || env.access.asked[0] != "single:usr_alice:usr_bob" {
				t.Fatalf("access checks = %v", env.access.asked)
			}
		})
	}
}

func TestMarkReadRejectsSeqAboveMax(t *testing.T) {
	env := newMarkReadEnv(t)
	env.states.progress = domainmodel.ReadProgress{HasReadSeq: 0, MaxSeq: 10}

	_, err := env.handler.Handle(context.Background(), markReadCmd(11))
	if err == nil || err.Error() != "has_read_seq cannot exceed max_seq" {
		t.Fatalf("err = %v, want the max-seq contract message", err)
	}
	if domainerrors.CodeOf(err) != domainerrors.CodeInvalidArgument {
		t.Fatalf("code = %v, want invalid_argument", domainerrors.CodeOf(err))
	}
}

// TestMarkReadRejectsNegativeBeforeTouchingStorage keeps the original ordering:
// a negative watermark is invalid before any repair/transaction happens.
func TestMarkReadRejectsNegativeBeforeTouchingStorage(t *testing.T) {
	env := newMarkReadEnv(t)
	_, err := env.handler.Handle(context.Background(), markReadCmd(-1))
	if err == nil || err.Error() != "has_read_seq must be greater than or equal to 0" {
		t.Fatalf("err = %v", err)
	}
	if env.states.repairCount() != 0 || env.uow.calls != 0 {
		t.Fatalf("negative watermark touched storage: repair=%d tx=%d", env.states.repairCount(), env.uow.calls)
	}
}

func TestMarkReadMapsNotFound(t *testing.T) {
	env := newMarkReadEnv(t)
	env.states.lockErr = domainerrors.ErrNotFound
	_, err := env.handler.Handle(context.Background(), markReadCmd(1))
	if err == nil || err.Error() != "conversation not found" {
		t.Fatalf("err = %v, want conversation not found", err)
	}
	if domainerrors.CodeOf(err) != domainerrors.CodeNotFound {
		t.Fatalf("code = %v, want not_found", domainerrors.CodeOf(err))
	}
}

func TestMarkReadPropagatesForbidden(t *testing.T) {
	env := newMarkReadEnv(t)
	env.access.err = domainerrors.Forbidden("caller is not a conversation participant")
	_, err := env.handler.Handle(context.Background(), markReadCmd(1))
	if err == nil || domainerrors.CodeOf(err) != domainerrors.CodeForbidden {
		t.Fatalf("err = %v, want forbidden", err)
	}
	if env.uow.calls != 0 {
		t.Fatal("forbidden mark read must not open a transaction")
	}
}

func mustParseConversation(t *testing.T, raw string) domainmodel.ConversationID {
	t.Helper()
	conversationID, err := domainmodel.ParseConversationID(raw)
	if err != nil {
		t.Fatalf("ParseConversationID(%q): %v", raw, err)
	}
	return conversationID
}

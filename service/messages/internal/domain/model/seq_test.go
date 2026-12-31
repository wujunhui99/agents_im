package model_test

import (
	"testing"

	domainerrors "github.com/wujunhui99/agents_im/service/messages/internal/domain/errors"
	"github.com/wujunhui99/agents_im/service/messages/internal/domain/model"
	"github.com/wujunhui99/agents_im/service/messages/internal/domain/service"
)

func TestSeqRangeInvariants(t *testing.T) {
	if _, err := model.NewSeqRange(0, 3); err == nil {
		t.Fatal("range starting at 0 must be rejected")
	}
	if _, err := model.NewSeqRange(5, 4); err == nil {
		t.Fatal("range whose end precedes its start must be rejected")
	}
	seqRange, err := model.NewSeqRange(4, 6)
	if err != nil {
		t.Fatalf("NewSeqRange: %v", err)
	}
	if seqRange.Count() != 3 || seqRange.First() != 4 || seqRange.Last() != 6 {
		t.Fatalf("range = %+v", seqRange)
	}
	if _, err := seqRange.At(3); err == nil {
		t.Fatal("out-of-bounds index must be rejected")
	}
	if seq, err := seqRange.At(2); err != nil || seq != 6 {
		t.Fatalf("At(2) = %d/%v", seq, err)
	}
}

func TestRangeFromUpperBound(t *testing.T) {
	seqRange, err := model.RangeFromUpperBound(12, 5)
	if err != nil {
		t.Fatalf("RangeFromUpperBound: %v", err)
	}
	if seqRange.First() != 8 || seqRange.Last() != 12 {
		t.Fatalf("range = %+v, want [8,12]", seqRange)
	}
	if _, err := model.RangeFromUpperBound(2, 5); err == nil {
		t.Fatal("upper bound smaller than count must be rejected")
	}
	if _, err := model.RangeFromUpperBound(5, 0); err == nil {
		t.Fatal("zero count must be rejected")
	}
}

func TestAssignSeqsIsContiguousInBatchOrder(t *testing.T) {
	seqRange, err := model.NewSeqRange(11, 13)
	if err != nil {
		t.Fatalf("NewSeqRange: %v", err)
	}
	messages := make([]*model.Message, 3)
	for index := range messages {
		message := newSingleMessage(t)
		message.ID = model.MessageID(2000 + index)
		messages[index] = message
	}
	if err := service.AssignSeqs(seqRange, messages); err != nil {
		t.Fatalf("AssignSeqs: %v", err)
	}
	for index, message := range messages {
		if got := message.Seq.Int64(); got != int64(11+index) {
			t.Fatalf("message[%d] seq = %d, want %d", index, got, 11+index)
		}
	}

	if err := service.AssignSeqs(seqRange, messages[:2]); err == nil {
		t.Fatal("a range that does not match the batch size must be rejected")
	}
}

func TestNormalizePullRange(t *testing.T) {
	pullRange, err := model.NormalizePullRange(0, 0, 0, "")
	if err != nil {
		t.Fatalf("NormalizePullRange: %v", err)
	}
	if pullRange.FromSeq != 1 || pullRange.Limit != 50 || pullRange.Order != model.OrderAsc {
		t.Fatalf("range = %+v", pullRange)
	}

	pullRange, err = model.NormalizePullRange(3, 9, 5000, "DESC")
	if err != nil {
		t.Fatalf("NormalizePullRange: %v", err)
	}
	if pullRange.Limit != 500 || pullRange.Order != model.OrderDesc {
		t.Fatalf("range = %+v", pullRange)
	}

	cases := []struct {
		name            string
		from, to, limit int
	}{
		{name: "negative from", from: -1},
		{name: "negative to", to: -1},
		{name: "negative limit", limit: -1},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if _, err := model.NormalizePullRange(int64(testCase.from), int64(testCase.to), testCase.limit, ""); err == nil {
				t.Fatal("expected rejection")
			}
		})
	}
	if _, err := model.NormalizePullRange(1, 2, 10, "sideways"); err == nil ||
		domainerrors.CodeOf(err) != domainerrors.CodeInvalidArgument {
		t.Fatalf("bad order err = %v", err)
	}
}

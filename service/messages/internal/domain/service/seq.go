// Package service holds the messages context's domain services: pure policy that
// spans more than one entity but still needs no framework, database or
// transport.
package service

import (
	"context"

	domainerrors "github.com/wujunhui99/agents_im/service/messages/internal/domain/errors"
	"github.com/wujunhui99/agents_im/service/messages/internal/domain/model"
)

// SeqAllocator is the domain port for reserving a contiguous block of
// conversation seqs. The write path's batcher implements the same semantics
// internally today; the interface is the seam for callers (and Phase 2
// infrastructure) that need an explicit allocation.
type SeqAllocator interface {
	// Allocate reserves count consecutive seqs for a conversation and returns
	// them as a validated range. The conversation row must exist (or be created)
	// inside the same transaction as the caller's writes.
	Allocate(ctx context.Context, conversation model.Conversation, count int) (model.SeqRange, error)
}

// AssignSeqs gives each message, in order, the next seq of the range. It is the
// pure rule the batched write path relies on: seqs are unique, contiguous and
// follow the request order of the batch.
func AssignSeqs(seqRange model.SeqRange, messages []*model.Message) error {
	if len(messages) != seqRange.Count() {
		return domainerrors.InvalidArgument("seq range size does not match the message batch")
	}
	for index, message := range messages {
		if message == nil {
			return domainerrors.InvalidArgument("message batch contains a nil message")
		}
		seq, err := seqRange.At(index)
		if err != nil {
			return err
		}
		if err := message.AssignSeq(seq); err != nil {
			return err
		}
	}
	return nil
}

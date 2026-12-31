package postgres

import (
	"context"

	"github.com/wujunhui99/agents_im/service/messages/internal/infrastructure/errormap"
	"github.com/wujunhui99/agents_im/service/messages/internal/writebatch"

	domainerrors "github.com/wujunhui99/agents_im/service/messages/internal/domain/errors"
	domainmodel "github.com/wujunhui99/agents_im/service/messages/internal/domain/model"
	"github.com/wujunhui99/agents_im/service/messages/internal/domain/repository"
	msgmodel "github.com/wujunhui99/agents_im/service/messages/internal/model"
)

// messageRepository implements repository.MessageRepository. The write path
// delegates to the existing group-commit batcher, so batching, seq allocation
// and idempotency semantics are byte-for-byte the pre-DDD behaviour.
type messageRepository struct {
	messages msgmodel.MessagesModel
	batcher  *writebatch.Batcher
}

var _ repository.MessageRepository = (*messageRepository)(nil)

func (r *messageRepository) Append(ctx context.Context, message *domainmodel.Message, conversation domainmodel.Conversation) (repository.AppendResult, error) {
	if r.batcher == nil {
		return repository.AppendResult{}, domainerrors.Internal("message write batcher is not configured")
	}
	row, err := toRow(message)
	if err != nil {
		return repository.AppendResult{}, err
	}
	result, err := r.batcher.Submit(ctx, writebatch.Item{
		Row:          row,
		Conversation: toUpsertParams(conversation),
	})
	if err != nil {
		return r.resolveAppendError(ctx, message, err)
	}
	if result.Row == nil {
		return repository.AppendResult{}, domainerrors.Internal("message persistence returned no row")
	}
	return repository.AppendResult{Message: fromRow(result.Row), Deduplicated: result.Deduplicated}, nil
}

// AppendBatch routes one conversation's ordered messages through the same
// group-commit batcher, so the SQL (one seq-range reservation + one multi-row
// insert) and the idempotency semantics are shared with the synchronous path.
func (r *messageRepository) AppendBatch(ctx context.Context, messages []*domainmodel.Message, conversation domainmodel.Conversation) ([]repository.AppendResult, error) {
	if r.batcher == nil {
		return nil, domainerrors.Internal("message write batcher is not configured")
	}
	if len(messages) == 0 {
		return nil, nil
	}
	items := make([]writebatch.Item, len(messages))
	for i, message := range messages {
		row, err := toRow(message)
		if err != nil {
			return nil, err
		}
		items[i] = writebatch.Item{
			Row:          row,
			Conversation: toUpsertParams(conversation),
		}
	}
	results, err := r.batcher.SubmitBatch(ctx, items)
	if err != nil {
		if msgmodel.IsPostgresCheckViolation(err) {
			return nil, domainerrors.InvalidArgument("invalid message")
		}
		return nil, errormap.FromStorageError(err)
	}
	out := make([]repository.AppendResult, len(results))
	for i, result := range results {
		if result.Row == nil {
			return nil, domainerrors.Internal("message persistence returned no row")
		}
		out[i] = repository.AppendResult{Message: fromRow(result.Row), Deduplicated: result.Deduplicated}
	}
	return out, nil
}

// resolveAppendError keeps the pre-DDD error semantics for the two storage
// failures the write path treats specially:
//
//   - 23505 (unique idempotency key): a race the batcher could not resolve is
//     re-read here; the same payload becomes a deduplicated success, a different
//     payload an idempotency conflict;
//   - 23514 (CHECK constraint): the row is invalid, surfaced as INVALID_ARGUMENT.
func (r *messageRepository) resolveAppendError(ctx context.Context, message *domainmodel.Message, err error) (repository.AppendResult, error) {
	if msgmodel.IsPostgresUniqueViolation(err) {
		existing, findErr := r.messages.FindBySenderClient(ctx, message.SenderID, message.ClientMsgID)
		if findErr != nil {
			// The unique index says a row exists but it cannot be read back: this
			// is a server-side defect, so keep the pre-DDD "internal" outcome
			// (never leak a not-found to the client for a committed key).
			return repository.AppendResult{}, domainerrors.InternalWithCause(findErr)
		}
		if existing.PayloadHash != message.PayloadHash {
			return repository.AppendResult{}, domainerrors.ErrIdempotentConflict
		}
		return repository.AppendResult{Message: fromRow(existing), Deduplicated: true}, nil
	}
	if msgmodel.IsPostgresCheckViolation(err) {
		return repository.AppendResult{}, domainerrors.InvalidArgument("invalid message")
	}
	return repository.AppendResult{}, errormap.FromStorageError(err)
}

func (r *messageRepository) FindBySenderClient(ctx context.Context, senderID, clientMsgID string) (*domainmodel.Message, error) {
	if r.messages == nil {
		return nil, domainerrors.Internal("message repository is not configured")
	}
	row, err := r.messages.FindBySenderClient(ctx, senderID, clientMsgID)
	if err != nil {
		return nil, errormap.FromStorageError(err)
	}
	return fromRow(row), nil
}

func (r *messageRepository) ListRange(ctx context.Context, conversationID domainmodel.ConversationID, fromSeq, toSeq, maxSeq domainmodel.Seq, limit int, order domainmodel.Order) (domainmodel.MessagePage, error) {
	if r.messages == nil {
		return domainmodel.MessagePage{}, domainerrors.Internal("message repository is not configured")
	}
	rows, isEnd, nextSeq, err := r.messages.GetMessagesInRange(ctx,
		conversationID.String(), fromSeq.Int64(), toSeq.Int64(), maxSeq.Int64(), limit, order.String())
	if err != nil {
		return domainmodel.MessagePage{}, errormap.FromStorageError(err)
	}
	messages := make([]*domainmodel.Message, 0, len(rows))
	for _, row := range rows {
		messages = append(messages, fromRow(row))
	}
	return domainmodel.MessagePage{
		Messages: messages,
		IsEnd:    isEnd,
		NextSeq:  domainmodel.Seq(nextSeq),
	}, nil
}

func (r *messageRepository) Count(ctx context.Context) (int64, error) {
	if r.messages == nil {
		return 0, domainerrors.Internal("message repository is not configured")
	}
	count, err := r.messages.CountMessages(ctx)
	if err != nil {
		return 0, errormap.FromStorageError(err)
	}
	return count, nil
}
